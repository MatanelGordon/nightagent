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
// sftpSweepMost of them at a time.
//
// The age is the time of the file against the time of the temp folder, which the
// server moves on whenever a file in it is made, renamed or removed. So both are
// of one clock, and a NightAgent with a wrong clock never takes a file that is
// still written. On a server that does not move the time of a folder nothing is
// swept. now only guards against a folder whose time is more than a day ahead,
// which is not the time of a clock that can be trusted.
//
// On a server without posix-rename a temp file can be the only copy of a file
// (source_sftp_write.go), so there nothing is deleted.
func sftpSweepTemp(conn *sftpConn, root string, now time.Time) (removed int, err error) {
	if !conn.renamesAtomically() {
		return 0, nil
	}
	folder, changed, err := sftpOwnTemp(conn, root)
	if err != nil || folder == "" {
		return 0, err
	}
	if changed.Sub(now) > sftpTempAge {
		return 0, nil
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
		if !sftpTempPattern.MatchString(info.Name()) || !info.Mode().IsRegular() || changed.Sub(info.ModTime()) <= sftpTempAge {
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

// sftpOwnTemp is the temp folder below root and its time, or "" when there is
// none. It makes nothing, and a link on the way is refused.
func sftpOwnTemp(conn *sftpConn, root string) (folder string, changed time.Time, err error) {
	conn.allow(sftpAnswerBytes)
	current := path.Clean(root)
	for _, name := range []string{sftpOwnFolder, sftpTempFolder} {
		next, err := sftpBelow(current, name)
		if err != nil {
			return "", changed, err
		}
		info, err := conn.Lstat(next)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "", changed, nil
		case err != nil:
			return "", changed, conn.problem(err)
		case !info.IsDir():
			return "", changed, fmt.Errorf("%s: %w", name, errSFTPNotFolder)
		}
		current, changed = next, info.ModTime()
	}
	return current, changed, nil
}
