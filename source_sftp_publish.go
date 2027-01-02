// The copies of the answers of an SFTP source: the files of one step of a run
// go below the answers folder, and what an earlier copy of the step left there
// and the run no longer has is removed. Every server name is untrusted, and
// no link is followed.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"path"
	"strings"

	"github.com/pkg/sftp"
)

const (
	// sftpStaleDepth is how deep below the folder of a step a copy looks for old files.
	sftpStaleDepth = 32
	// sftpStaleBatch is how many old files one call of the pool removes.
	sftpStaleBatch = 100
)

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
// stops the rest, and the copy is repeated as a whole (it is safe to repeat).
func (s *sftpSource) Publish(ctx context.Context, out outputSet) error {
	if s.outputs == "" || s.config.ReadOnly || (len(out.Files) == 0 && out.Folder == "") {
		return nil
	}
	if len(out.Files) > sftpMaxOutputFiles {
		return fmt.Errorf("the step has more than %d output files", sftpMaxOutputFiles)
	}
	files, present, problems := sftpPublishPlan(out)
	if err := s.withWrite(ctx, func(conn *sftpConn) error { return sftpPrepareOutputs(conn, s.folder, s.outputs) }); err != nil {
		return sftpShort(errors.Join(append(problems, err)...))
	}
	stopped := false
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			problems, stopped = append(problems, err), true
			break
		}
		if err := s.publishFile(ctx, file); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", file.rel, err))
			if sftpPublishStops(err) {
				stopped = true
				break
			}
		}
	}
	if out.Folder != "" && !stopped {
		if err := s.removeStale(ctx, out.Folder, present); err != nil {
			problems = append(problems, err)
		}
	}
	return sftpShort(errors.Join(problems...))
}

// sftpPublishPlan checks every path of the step before anything is sent. A bad
// path is a problem of its own file. present holds every valid path, also of
// a file that fails, so that the older copy of it is not taken for a stale one.
func sftpPublishPlan(out outputSet) (files []sftpPublishFile, present map[string]bool, problems []error) {
	present = map[string]bool{}
	for _, item := range out.Files {
		parts, err := sftpOutputParts(item.Rel)
		if err != nil {
			problems = append(problems, fmt.Errorf("invalid output path %q: %w", item.Rel, err))
			continue
		}
		present[strings.Join(parts, "/")] = true
		files = append(files, sftpPublishFile{rel: item.Rel, parts: parts, local: item.Path})
	}
	return files, present, problems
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

// removeStale removes what the folder of the step holds and the step no longer
// has. It looks first, and removes in batches, each in a call of its own, so
// that a large folder does not use the time of one call.
func (s *sftpSource) removeStale(ctx context.Context, folder string, present map[string]bool) error {
	prefix := strings.Split(strings.TrimSuffix(folder, "/"), "/")
	if !validOutputRel(folder) {
		return fmt.Errorf("invalid output folder %q", folder)
	}
	for _, part := range prefix {
		if err := sftpElement(part); err != nil {
			return fmt.Errorf("invalid output folder %q: %w", folder, err)
		}
	}
	if prefix[0] == sftpOwnFolder {
		return fmt.Errorf("invalid output folder %q: %s is the folder of NightAgent", folder, sftpOwnFolder)
	}
	var stale sftpStale
	err := s.withWrite(ctx, func(conn *sftpConn) (err error) {
		stale, err = sftpFindStale(conn, s.outputs, prefix, present)
		return err
	})
	if err != nil {
		return err
	}
	problems := []error{stale.problem}
	remove := func(items [][]string, folders bool) error {
		for start := 0; start < len(items); start += sftpStaleBatch {
			batch := items[start:min(start+sftpStaleBatch, len(items))]
			err := s.withWrite(ctx, func(conn *sftpConn) error { return sftpRemoveStale(conn, s.outputs, batch, folders) })
			if err != nil && sftpPublishStops(err) {
				return err
			}
			problems = append(problems, err)
		}
		return nil
	}
	// The folders go last and deepest first. One that is not empty stays.
	if err := errors.Join(remove(stale.files, false), remove(stale.folders, true)); err != nil {
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}

// sftpStale is what a look at the folder of a step found. Each item is the
// names below the answers folder. folders are deepest first.
type sftpStale struct {
	files   [][]string
	folders [][]string
	problem error
}

// sftpFindStale lists the folder of a step and collects the files and links
// that are not in present. A link is never followed: it is collected as a link.
func sftpFindStale(conn *sftpConn, root string, prefix []string, present map[string]bool) (sftpStale, error) {
	var found sftpStale
	current := path.Clean(root)
	for _, name := range prefix {
		conn.allow(sftpAnswerBytes)
		current = path.Join(current, name)
		info, err := conn.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			return found, nil
		}
		if err = conn.problem(err); err != nil {
			return found, fmt.Errorf("the output folder %s cannot be looked at: %w", name, err)
		}
		if !info.IsDir() {
			return found, fmt.Errorf("the output folder %s: %w", name, errSFTPNotFolder)
		}
	}
	seen := 0
	var walk func(names []string) error
	walk = func(names []string) error {
		full, err := sftpBelow(root, names...)
		if err != nil {
			return err
		}
		conn.allow(sftpListBytes)
		infos, err := conn.ReadDirContext(conn.ctx, full)
		if err = conn.problem(err); err != nil {
			return fmt.Errorf("the output folder %s cannot be listed: %w", path.Base(full), err)
		}
		for _, info := range infos {
			if seen++; seen > sftpMaxOutputFiles {
				return fmt.Errorf("the output folder has more than %d entries", sftpMaxOutputFiles)
			}
			// The server chooses these names, so each one is checked like any other.
			if err := sftpElement(info.Name()); err != nil {
				found.problem = errors.Join(found.problem, fmt.Errorf("an entry of the output folder has a name that is not used: %w", err))
				continue
			}
			item := append(append([]string{}, names...), info.Name())
			switch {
			case info.Mode()&fs.ModeSymlink == 0 && info.IsDir():
				if len(item)-len(prefix) >= sftpStaleDepth {
					return fmt.Errorf("the output folder is deeper than %d levels", sftpStaleDepth)
				}
				if err := walk(item); err != nil {
					return err
				}
				found.folders = append(found.folders, item)
			case !present[strings.Join(item, "/")]:
				found.files = append(found.files, item)
			}
		}
		return nil
	}
	return found, walk(prefix)
}

// sftpRemoveStale removes files and links, or empty folders. A missing one is
// done already, a folder that is not empty is left, and a file that cannot be
// removed does not stop the others. Only a lost connection or the end of the
// time ends the batch.
func sftpRemoveStale(conn *sftpConn, root string, items [][]string, folders bool) error {
	var problems []error
	for _, names := range items {
		if err := conn.ctx.Err(); err != nil {
			return conn.problem(err)
		}
		full, err := sftpBelow(root, names...)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		conn.allow(sftpAnswerBytes)
		if folders {
			err = conn.problem(conn.RemoveDirectory(full))
			if err != nil && sftpPublishStops(err) {
				return err
			}
			continue // a folder with a file in it is not a problem
		}
		if err = sftpRemoveFile(conn, full); err != nil && !errors.Is(err, fs.ErrNotExist) {
			err = fmt.Errorf("%s cannot be removed: %w", path.Base(full), err)
			if sftpPublishStops(err) {
				return err
			}
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}
