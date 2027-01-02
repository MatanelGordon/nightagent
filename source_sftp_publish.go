// The copies of the answers of an SFTP source: the files of one step of a run
// go below the answers folder, and what an earlier copy of the step left there
// and the run no longer has is removed (source_sftp_publish_stale.go). Every
// server name is untrusted, and no link is followed.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/pkg/sftp"
)

// sftpCopiedBatch is how many files one call of the pool looks at, to find the
// ones that an earlier try copied already.
const sftpCopiedBatch = 50

// sftpPublishFile is one file to copy: the folders below the answers folder
// and then the name, each one path element.
type sftpPublishFile struct {
	rel   string
	parts []string
	local string
}

// Publish copies the files of one step below the answers folder. Nothing
// happens without an answers folder. A file that cannot be copied does not
// stop the others; a lost connection, the end of the time or a closed source
// stops the rest. The copy is safe to repeat, and a repeat does not send again
// what has arrived.
func (s *sftpSource) Publish(ctx context.Context, out outputSet) error {
	if s.outputs == "" || s.config.ReadOnly || (len(out.Files) == 0 && out.Folder == "") {
		return nil
	}
	if len(out.Files) > sftpMaxOutputFiles {
		return fmt.Errorf("the step has more than %d output files", sftpMaxOutputFiles)
	}
	problems := &sftpProblems{}
	files, present := sftpPublishPlan(out, problems)
	err := s.withWrite(ctx, func(conn *sftpConn) error { return sftpPrepareOutputs(conn, s.folder, s.outputs) })
	copied := map[string]bool{}
	if err == nil {
		err = s.copyFiles(ctx, files, copied, problems)
	}
	if err == nil && out.Folder != "" {
		err = s.removeStale(ctx, out.Folder, present, copied, problems)
	}
	if err == nil {
		// What a broken copy left behind only takes room, and the next copy tries
		// again, so a failure here fails nothing.
		_ = s.withWrite(ctx, func(conn *sftpConn) error {
			_, err := sftpSweepTemp(conn, s.outputs, time.Now())
			return err
		})
	}
	return sftpShort(problems.with(err))
}

// copyFiles copies the files and notes in copied which of them are there. An
// error ends the copy; what only one file has goes to problems.
func (s *sftpSource) copyFiles(ctx context.Context, files []sftpPublishFile, copied map[string]bool, problems *sftpProblems) error {
	for batch := range slices.Chunk(files, sftpCopiedBatch) {
		if err := s.withWrite(ctx, func(conn *sftpConn) error { return sftpFindCopied(conn, s.outputs, batch, copied) }); err != nil {
			return err
		}
		for _, file := range batch {
			name := strings.Join(file.parts, "/")
			if copied[name] {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			err := s.publishFile(ctx, file)
			if err != nil {
				err = fmt.Errorf("%s: %w", file.rel, err)
				if sftpPublishStops(err) {
					return err
				}
				problems.add(err)
				continue
			}
			copied[name] = true
		}
	}
	return nil
}

// sftpFindCopied notes which files are on the server already: a regular file of
// the same size that is not older than the local one. A large step that did not
// end within its time goes on from there at the next try, instead of sending
// its first files again for ever. Whatever cannot be told is copied.
func sftpFindCopied(conn *sftpConn, root string, files []sftpPublishFile, copied map[string]bool) error {
	above, usable := "", false
	for _, file := range files {
		local, err := os.Lstat(file.local)
		if err != nil || !local.Mode().IsRegular() {
			continue // the copy says what is wrong with it
		}
		full, err := sftpBelow(root, file.parts...)
		if err != nil {
			continue
		}
		parent := file.parts[:len(file.parts)-1]
		if joined := "/" + strings.Join(parent, "/"); joined != above {
			err := sftpCheckFolders(conn, root, parent...)
			if err != nil && sftpPublishStops(err) {
				return err
			}
			above, usable = joined, err == nil
		}
		if !usable {
			continue
		}
		conn.allow(sftpAnswerBytes)
		info, err := conn.Lstat(full)
		if err = conn.problem(err); err != nil {
			if sftpPublishStops(err) {
				return err
			}
			continue
		}
		if info.Mode().IsRegular() && info.Size() == local.Size() && !info.ModTime().Before(local.ModTime()) {
			copied[strings.Join(file.parts, "/")] = true
		}
	}
	return nil
}

// sftpPublishPlan checks every path of the step before anything is sent. A bad
// path is a problem of its own file. present holds every valid path, also of
// a file that fails, so that the older copy of it is not taken for a stale one.
func sftpPublishPlan(out outputSet, problems *sftpProblems) (files []sftpPublishFile, present map[string]bool) {
	present = map[string]bool{}
	for _, item := range out.Files {
		parts, err := sftpOutputParts(item.Rel)
		if err != nil {
			problems.add(fmt.Errorf("invalid output path %q: %w", item.Rel, err))
			continue
		}
		present[strings.Join(parts, "/")] = true
		files = append(files, sftpPublishFile{rel: item.Rel, parts: parts, local: item.Path})
	}
	return files, present
}

// sftpOutputParts splits the relative path of an output file into names. A
// name may start with a dot, except that of the folder of NightAgent itself.
func sftpOutputParts(rel string) ([]string, error) {
	if !validOutputRel(rel) || strings.HasSuffix(rel, "/") {
		return nil, errors.New("not a relative path below the answers folder")
	}
	parts := strings.Split(rel, "/")
	for _, part := range parts {
		if err := sftpElement(part); err != nil {
			return nil, err
		}
	}
	if parts[0] == sftpOwnFolder {
		return nil, fmt.Errorf("%s is the folder of NightAgent", sftpOwnFolder)
	}
	return parts, nil
}

// publishFile copies one local file. The file must be a regular one and the
// same that is there under its name, and is never larger than sftpMaxOutputBytes.
func (s *sftpSource) publishFile(ctx context.Context, file sftpPublishFile) error {
	input, info, err := openRegular(file.local)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	if info.Size() > sftpMaxOutputBytes {
		return fmt.Errorf("the file is larger than %d bytes", sftpMaxOutputBytes)
	}
	return s.writeFile(ctx, sftpWrite{Root: s.outputs, Rel: file.parts, Content: input, Size: info.Size(), Replace: true})
}

// sftpPublishStops says whether an error ends the copy of the other files too:
// the connection is lost, the time is over or the source is closed. A refusal
// of one file, such as a link in its place, does not.
func sftpPublishStops(err error) bool {
	var connect *sftpConnectError
	for _, stop := range []error{
		errSFTPPoolClosed, errSFTPPoolBusy, errSFTPPoolWait, errSFTPPoolDown, errSFTPSessionLimit, errSFTPSignIn,
		errSFTPHostKey, errSFTPLate, errSFTPTooMuch, errSFTPUncertain, sftp.ErrSSHFxConnectionLost,
		io.EOF, io.ErrUnexpectedEOF, net.ErrClosed, context.Canceled, context.DeadlineExceeded,
	} {
		if errors.Is(err, stop) {
			return true
		}
	}
	return errors.As(err, &connect)
}

// sftpPrepareOutputs makes sure that the answers folder can be written: it is
// a folder (a link to one is the owner's choice), it is not the prompts folder
// under another name, and it is made when only its last element is missing.
func sftpPrepareOutputs(conn *sftpConn, folder, outputs string) error {
	if err := sftpKeepApart(conn, folder, outputs); err != nil {
		return err
	}
	conn.allow(sftpAnswerBytes)
	info, err := conn.Stat(outputs)
	if errors.Is(err, fs.ErrNotExist) {
		parent, parentErr := conn.Stat(path.Dir(outputs))
		if parentErr != nil || !parent.IsDir() {
			return errors.New("the answers folder cannot be made: the folder above it is missing or is not a folder")
		}
		// A server need not resolve a name that is missing, so the comparison above
		// can have found nothing. The folder above it has a real name, and a link
		// there may lead to the prompts.
		if err := sftpNewApart(conn, folder, outputs); err != nil {
			return err
		}
		made := conn.Mkdir(outputs)
		// Another NightAgent may have made it just now, so the look decides.
		if info, err = conn.Stat(outputs); err != nil && made != nil {
			err = made
		}
	}
	if err = conn.problem(err); err != nil {
		return fmt.Errorf("the answers folder cannot be opened: %w", err)
	}
	if !info.IsDir() {
		return errors.New("the answers folder is not a folder")
	}
	return nil
}
