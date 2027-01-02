// The write checks of an SFTP source. A check writes a small file of its own
// below .nightagent/tmp, renames it and removes it, so it proves what a claim,
// a put and a copy of answers need, and it never touches a prompt.

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"time"
)

// sftpNoAtomicRename is the warning for a server without posix-rename.
const sftpNoAtomicRename = "This server has no atomic rename (posix-rename@openssh.com), so use this folder with one NightAgent only."

// checkWriting adds the checks "write" and, with an answers folder, "outputs"
// to a health that is good so far. A source that was not used yet opens one
// connection of its own and closes it. A source in use takes a write
// connection of its pool, never the health one.
func (s *sftpSource) checkWriting(ctx context.Context, health *sourceHealth) {
	if s.isClosed() {
		return
	}
	var conn *sftpConn
	run := s.withWrite
	if s.startedPool() == nil {
		var err error
		if conn, err = sftpConnect(ctx, s.target); err != nil {
			health.add(checkWrite, "the connection for the write check failed: "+sftpDetail(err), time.Now())
			return
		}
		defer func() {
			if err := conn.Close(); err != nil {
				health.Warnings = append(health.Warnings, "the connection did not close: "+sftpDetail(err))
			}
		}()
		run = func(_ context.Context, do func(*sftpConn) error) error { return do(conn) }
	}
	started := time.Now()
	atomic := false
	err := run(ctx, func(conn *sftpConn) (err error) {
		atomic = conn.renamesAtomically()
		if !atomic && s.claimMode == sftpClaimAtomic {
			return errSFTPNotAtomic
		}
		return sftpProbe(conn, s.folder)
	})
	written := health.add(checkWrite, s.probeProblem(err, "the prompts folder"), started)
	if written && !atomic {
		health.Warnings = append(health.Warnings, sftpNoAtomicRename)
	}
	if s.outputs == "" || !written {
		return
	}
	started = time.Now()
	err = run(ctx, func(conn *sftpConn) error {
		if err := sftpPrepareOutputs(conn, s.folder, s.outputs); err != nil {
			return err
		}
		return sftpProbe(conn, s.outputs)
	})
	health.add(checkOutputs, s.probeProblem(err, "the answers folder"), started)
}

// probeProblem is the text of a failed write check, or empty.
func (s *sftpSource) probeProblem(err error, where string) string {
	if err == nil {
		return ""
	}
	return sftpDetail(fmt.Errorf("NightAgent cannot write to %s: %w", where, s.poolProblem(err)))
}

// sftpKeepApart refuses an answers folder that is the prompts folder or is
// inside it or holds it, under whatever names: the server resolves the links.
// A folder that does not exist yet has no other name, so it is not compared.
func sftpKeepApart(conn *sftpConn, folder, outputs string) error {
	resolved, ok, err := sftpRealPath(conn, folder)
	if err != nil || !ok {
		return err
	}
	other, ok, err := sftpRealPath(conn, outputs)
	if err != nil || !ok {
		return err
	}
	return sftpApart(resolved, other)
}

// sftpNewApart is sftpKeepApart for an answers folder that is about to be made.
func sftpNewApart(conn *sftpConn, folder, outputs string) error {
	resolved, ok, err := sftpRealPath(conn, folder)
	if err != nil || !ok {
		return err
	}
	above, ok, err := sftpRealPath(conn, path.Dir(outputs))
	if err != nil || !ok {
		return err
	}
	return sftpApart(resolved, path.Join(above, path.Base(outputs)))
}

// sftpApart compares the real names of the prompts folder and the answers folder.
func sftpApart(folder, outputs string) error {
	if sftpInside(folder, outputs) || sftpInside(outputs, folder) {
		return errors.New("the answers folder and the prompts folder are the same place on the server, or one is inside the other (a link may lead there)")
	}
	return nil
}

// sftpRealPath asks the server for the real name of a folder. A folder that is
// missing gives ok false.
func sftpRealPath(conn *sftpConn, folder string) (resolved string, ok bool, err error) {
	conn.allow(sftpAnswerBytes)
	resolved, err = conn.RealPath(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err = conn.problem(err); err != nil {
		return "", false, fmt.Errorf("the folder %s cannot be resolved: %w", path.Base(folder), err)
	}
	return path.Clean(resolved), true, nil
}

// sftpProbe writes a small file below <root>/.nightagent/tmp, renames it and
// removes it. The folders of NightAgent are made when they are missing.
func sftpProbe(conn *sftpConn, root string) (err error) {
	folder, err := sftpMakeFolders(conn, root, sftpOwnFolder, sftpTempFolder)
	if err != nil {
		return err
	}
	first, second, err := sftpProbeNames(folder)
	if err != nil {
		return err
	}
	var left []string // what this check made and is still there
	defer func() {
		// Whatever is left is removed. When the time of the call is over the
		// connection is closed and this does nothing: the sweep of old temp
		// files takes what is left then.
		for _, name := range left {
			conn.allow(sftpAnswerBytes)
			if removeErr := conn.Remove(name); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) && err == nil {
				err = fmt.Errorf("the test file %s could not be removed: %w", path.Base(name), conn.problem(removeErr))
			}
		}
	}()
	conn.allow(sftpAnswerBytes)
	file, err := conn.OpenFile(first, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		// What has the name, if anything, is not ours and is not removed.
		return fmt.Errorf("a test file cannot be made: %w", conn.problem(err))
	}
	left = []string{first}
	// The same steps as a put, by the same rules.
	err = sftpSetMode(conn, file, "a test file")
	if err == nil {
		_, err = file.Write([]byte("NightAgent tests this folder\n"))
	}
	if err == nil {
		err = sftpSync(conn, file)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("a test file cannot be written: %w", conn.problem(err))
	}
	conn.allow(sftpAnswerBytes)
	if conn.renamesAtomically() {
		err = conn.PosixRename(first, second)
	} else {
		err = conn.Rename(first, second)
	}
	if err != nil {
		err = fmt.Errorf("a test file cannot be renamed: %w", conn.problem(err))
		if _, lookErr := conn.Lstat(first); errors.Is(lookErr, fs.ErrNotExist) {
			left = []string{second} // it was done all the same
		}
		return err
	}
	left = []string{second}
	return nil
}

// sftpProbeNames makes two random names of 32 hex digits, which the sweep of
// old temp files takes for leftovers of a put, should the check never end.
func sftpProbeNames(folder string) (first, second string, err error) {
	var names [2]string
	for i := range names {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return "", "", err
		}
		names[i] = hex.EncodeToString(random[:])
	}
	if first, err = sftpBelow(folder, names[0]); err != nil {
		return "", "", err
	}
	second, err = sftpBelow(folder, names[1])
	return first, second, err
}
