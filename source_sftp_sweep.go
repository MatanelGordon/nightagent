package main

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"time"
)

var sftpTempPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// sftpSweepTemp deletes old leftovers in <root>/.nightagent/tmp: the temp files
// of writes whose connection or NightAgent ended. It takes only regular files
// with a name that NightAgent gives, older than sftpTempAge, and tries
// sftpSweepMost of them at a time. The age is the time of the file at the
// server against the clock here, so a server whose clock is more than a day
// behind could lose a write that is under way: that write then fails, and it
// never leaves a part of a file under its final name.
//
// On a server without posix-rename a temp file can be the only copy of a file
// (source_sftp_write.go), so there nothing is deleted.
func sftpSweepTemp(conn *sftpConn, root string, now time.Time) (removed int, err error) {
	if !conn.renamesAtomically() {
		return 0, nil
	}
	folder, err := sftpOwnTemp(conn, root)
	if err != nil || folder == "" {
		return 0, err
	}
	conn.allow(sftpListBytes)
	infos, err := conn.ReadDirContext(conn.ctx, folder)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("the temporary files cannot be listed: %w", conn.problem(err))
	}
	tried := 0
	for _, info := range infos {
		if !sftpTempPattern.MatchString(info.Name()) || !info.Mode().IsRegular() || now.Sub(info.ModTime()) <= sftpTempAge {
			continue
		}
		if tried++; tried > sftpSweepMost {
			break
		}
		full, err := sftpBelow(folder, info.Name())
		if err != nil {
			return removed, err
		}
		switch err = sftpRemoveFile(conn, full); {
		case err == nil:
			removed++
		case !errors.Is(err, fs.ErrNotExist): // another NightAgent may sweep too
			return removed, fmt.Errorf("a temporary file cannot be removed: %w", err)
		}
	}
	return removed, nil
}

// sftpOwnTemp is the temp folder below root, or "" when there is none. It makes
// nothing, and a link on the way is refused.
func sftpOwnTemp(conn *sftpConn, root string) (string, error) {
	conn.allow(sftpAnswerBytes)
	current := path.Clean(root)
	for _, name := range []string{sftpOwnFolder, sftpTempFolder} {
		next, err := sftpBelow(current, name)
		if err != nil {
			return "", err
		}
		info, err := conn.Lstat(next)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "", nil
		case err != nil:
			return "", conn.problem(err)
		case !info.IsDir():
			return "", fmt.Errorf("%s: %w", name, errSFTPNotFolder)
		}
		current = next
	}
	return current, nil
}
