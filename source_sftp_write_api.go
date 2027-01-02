// U1 owns this file: what every write to an SFTP source is built from.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"
)

const (
	sftpOwnFolder      = ".nightagent"
	sftpClaimsFolder   = "claims"
	sftpReplacedFolder = "replaced"
	sftpTempFolder     = "tmp"

	sftpNameBytes      = 255
	sftpPathBytes      = 4096
	sftpSegmentBytes   = 4 << 20 // written in one call of the pool
	sftpWriteAtOnce    = 8       // packets on their way at the same time
	sftpMaxOutputBytes = int64(1) << 30
	sftpMaxOutputFiles = 10000
	sftpFileMode       = 0640
	sftpSettleTime     = 5 * time.Second // to tidy up after a failed write
	sftpTempAge        = 24 * time.Hour
	sftpSweepMost      = 100

	sftpClaimAuto   = "auto"
	sftpClaimAtomic = "atomic"
)

var (
	errSFTPNoFiles    = errors.New("an SFTP source keeps no files beside its prompts")
	errSFTPNotFolder  = errors.New("it is a link or a file, not a folder")
	errSFTPNotAtomic  = errors.New("claim_mode is atomic, and the server does not offer posix-rename@openssh.com")
	errSFTPShortWrite = errors.New("the server kept another number of bytes than NightAgent wrote")
	errSFTPUncertain  = errors.New("the connection was lost before the server confirmed the write, so it is not known whether the file is there")
)

// sftpWrite is one file to write. Rel is the folders below Root and then the
// name, each one path element.
type sftpWrite struct {
	Root    string
	Rel     []string
	Content io.ReaderAt
	Size    int64
	Replace bool // false: a name that is taken gives fs.ErrExist
}

// withWrite runs one operation on a write connection of the pool.
func (s *sftpSource) withWrite(ctx context.Context, do func(*sftpConn) error) error {
	if s.config.ReadOnly {
		return errSFTPReadOnly
	}
	return s.withClass(ctx, sftpClassWrite, do)
}

// renamesAtomically says whether a rename is one step that replaces.
func (c *sftpConn) renamesAtomically() bool {
	version, ok := c.HasExtension("posix-rename@openssh.com")
	return ok && version == "1"
}

// sftpElement checks one path element. Unlike a prompt name it may start with a dot.
func sftpElement(name string) error {
	switch {
	case name == "":
		return errors.New("the name is empty")
	case name == "." || name == "..":
		return errors.New("the name is a dot part")
	case strings.ContainsAny(name, "/\\"):
		return errors.New("the name has a slash")
	case len(name) > sftpNameBytes:
		return fmt.Errorf("the name is longer than %d bytes", sftpNameBytes)
	case sftpHasControl(name):
		return errors.New("the name has a control character")
	}
	return nil
}

// sftpBelow joins checked names to a root. The result never leaves the root.
func sftpBelow(root string, names ...string) (string, error) {
	full := path.Clean(root)
	if !path.IsAbs(full) {
		return "", errors.New("the folder of the source is not absolute")
	}
	for _, name := range names {
		if err := sftpElement(name); err != nil {
			return "", wrongInput{fmt.Errorf("not a name on the server: %w", err)}
		}
		full = path.Join(full, name)
	}
	if len(full) > sftpPathBytes {
		return "", wrongInput{fmt.Errorf("the path is longer than %d bytes", sftpPathBytes)}
	}
	return full, nil
}

// sftpMakeFolders makes the folders below root that are missing. Each one must
// be a folder itself: a link is refused.
func sftpMakeFolders(conn *sftpConn, root string, names ...string) (string, error) {
	full, err := sftpBelow(root, names...)
	if err != nil {
		return "", err
	}
	current := path.Clean(root)
	for _, name := range names {
		conn.allow(sftpAnswerBytes)
		current = path.Join(current, name)
		info, err := conn.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			made := conn.Mkdir(current)
			// Another NightAgent may have made it just now, so the look decides.
			if info, err = conn.Lstat(current); err != nil && made != nil {
				err = made
			}
		}
		if err != nil {
			return "", fmt.Errorf("the folder %s cannot be made: %w", name, conn.problem(err))
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%s: %w", name, errSFTPNotFolder)
		}
	}
	return full, nil
}

// sftpMoveNew renames a file to a name that is free, and never replaces one.
func sftpMoveNew(conn *sftpConn, from, to string) error {
	conn.allow(sftpAnswerBytes)
	taken := &fs.PathError{Op: "rename", Path: path.Base(to), Err: fs.ErrExist}
	if _, err := conn.Lstat(to); err == nil {
		return taken
	} else if !errors.Is(err, fs.ErrNotExist) {
		return conn.problem(err)
	}
	err := conn.Rename(from, to)
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return conn.problem(err)
	}
	// OpenSSH says only "failure" for a name that was taken meanwhile.
	_, toErr := conn.Lstat(to)
	_, fromErr := conn.Lstat(from)
	if toErr == nil && fromErr == nil {
		return taken
	}
	return conn.problem(err)
}

// sftpRemoveFile deletes a file or a link, never a folder. A missing one gives
// fs.ErrNotExist.
func sftpRemoveFile(conn *sftpConn, full string) error {
	conn.allow(sftpAnswerBytes)
	info, err := conn.Lstat(full)
	if err == nil && info.IsDir() {
		return fmt.Errorf("%s is a folder", path.Base(full))
	}
	if err == nil {
		err = conn.Remove(full)
	}
	return conn.problem(err)
}
