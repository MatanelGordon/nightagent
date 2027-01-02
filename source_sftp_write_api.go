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

	"github.com/pkg/sftp"
)

const (
	sftpOwnFolder      = ".nightagent"
	sftpClaimsFolder   = "claims"
	sftpReplacedFolder = "replaced"
	sftpTempFolder     = "tmp"
	sftpKeptEnd        = ".kept" // after the name of a temp file that no sweep takes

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

// sftpCheckFolders says whether every folder below root is a folder itself. A
// link is refused: it would lead away. A missing one gives fs.ErrNotExist. A
// call of the pool that removes something asks this first, because what an
// earlier call saw can have been swapped since.
func sftpCheckFolders(conn *sftpConn, root string, names ...string) error {
	if _, err := sftpBelow(root, names...); err != nil {
		return err
	}
	current := path.Clean(root)
	for at, name := range names {
		conn.allow(sftpAnswerBytes)
		current = path.Join(current, name)
		info, err := conn.Lstat(current)
		if err = conn.problem(err); err != nil {
			return fmt.Errorf("the folder %s cannot be looked at: %w", conn.namedFolder(names, at), err)
		}
		if !info.IsDir() {
			return fmt.Errorf("%s: %w", conn.namedFolder(names, at), errSFTPNotFolder)
		}
	}
	return nil
}

// named is a name for an error text. A server that got the password at the
// sign-in can list a file with that name, and the text would carry it into the
// record of a run: such a name is left out.
func (c *sftpConn) named(name string) string { return sftpNamed(name, c.secret) }

// namedFolder is named for one of the folders below the root of a source. An own
// folder of NightAgent stays: a mask over a name that it always says would tell
// what the password is. It is known by its place, because a server can give any
// other folder the same name.
func (c *sftpConn) namedFolder(names []string, at int) string {
	switch strings.Join(names[:at+1], "/") {
	case sftpOwnFolder, sftpOwnFolder + "/" + sftpClaimsFolder, sftpOwnFolder + "/" + sftpReplacedFolder, sftpOwnFolder + "/" + sftpTempFolder:
		return names[at]
	}
	return c.named(names[at])
}

// sftpNamed is named for a caller without a connection. In the path of a claim
// only what the server chose is hidden: a mask over the claims folder would tell
// what the password is, and a person could not find the claim. No name that
// NightAgent takes from a server has a slash or starts with a dot, so below the
// claims folder the server cannot move the cut.
func sftpNamed(name, password string) string {
	if password == "" || !sftpHolds(name, password) {
		return name
	}
	const claims = "/" + sftpOwnFolder + "/" + sftpClaimsFolder
	at := strings.LastIndex(name+"/", claims+"/")
	if at < 0 {
		return "an entry"
	}
	kept, rest := name[:at+len(claims)], name[at+len(claims):]
	// The configured folder can hold the password too, so a match across the cut
	// is looked for without it.
	across := sftpHolds(claims+rest, password) && !sftpHolds(claims, password)
	if sftpHolds(rest, password) || across || !sftpHolds(kept, password) {
		return kept + "/an entry"
	}
	return name
}

// sftpSetMode gives a file that was just made its mode. A server that has no
// modes stores the file all the same, with its own default. Every other refusal
// fails, for a put and for the write check alike, so the check never passes
// where a put fails.
func sftpSetMode(conn *sftpConn, file *sftp.File, name string) error {
	if err := file.Chmod(sftpFileMode); err != nil && !sftpUnsupported(err) {
		return fmt.Errorf("the mode of %s cannot be set: %w", name, conn.problem(err))
	}
	return nil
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
		return fmt.Errorf("%s is a folder", conn.named(path.Base(full)))
	}
	if err == nil {
		err = conn.Remove(full)
	}
	return conn.problem(err)
}

// errSFTPClaimChanged is a claimed file that is not the one any more that was
// compared with the text of a run.
var errSFTPClaimChanged = errors.New("it changed after NightAgent compared it")

// sftpRemoveVersion deletes a file only when it still is the version that the
// caller decided about. That version must come from a look at the file itself
// too, because the times of a listing can be less exact. SFTP has no delete with
// a condition, so a write between this look and the delete is not seen, and
// neither is one that leaves the size and the second of the time as they were.
func sftpRemoveVersion(conn *sftpConn, full, version string) error {
	conn.allow(sftpAnswerBytes)
	info, err := conn.Lstat(full)
	if err != nil {
		return conn.problem(err)
	}
	if !info.Mode().IsRegular() || sftpVersion(info) != version {
		return errSFTPClaimChanged
	}
	return conn.problem(conn.Remove(full))
}
