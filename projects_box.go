package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// The box of a project that NightAgent made is the folder <id> in the projects
// folder. It holds a token, the folder that the agent works in, and a folder for
// the context. So the proof that NightAgent made it is never among the files of
// the user.

const (
	boxToken   = ".nightagent-project"
	boxWork    = "work"
	boxContext = "context"
)

// projectBox is what projects.json knows of a box. The token never leaves the
// service.
type projectBox struct {
	Token string `json:"token"`
	Inode uint64 `json:"inode,omitempty"` // of the folder work, or 0 until the box is finished
}

var (
	errBoxMissing  = errors.New("the folder of the project was not finished")
	errBoxOther    = errors.New("the folder with the ID of the project is not the one that NightAgent made for it")
	errStagingUsed = errors.New("a folder that was not finished has files that NightAgent did not put there")
)

// boxError is a failure with the point of the create where it happened.
type boxError struct {
	stage string
	error
}

func (e *boxError) Unwrap() error { return e.error }

// boxStep is called after each point of a create, and before the start of the
// service takes a box. Tests replace it to stop or to fail there.
var boxStep = func(stage string) error { return nil }

// newToken is 16 random bytes as small hex digits.
func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// readToken returns the token in a file. Only a regular file counts, and what
// is read is the file that was looked at, also when the name changes meanwhile.
func readToken(root *os.Root, name string) (string, error) {
	before, err := root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", errMarkMissing
	case err != nil:
		return "", err
	case !before.Mode().IsRegular():
		return "", errMarkDamaged
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	after, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(before, after) {
		return "", errMarkDamaged
	}
	content, err := io.ReadAll(io.LimitReader(file, 64))
	if err != nil {
		return "", err
	}
	token, whole := strings.CutSuffix(string(content), "\n")
	if !whole || !projectsRootID.MatchString(token) {
		return "", errMarkDamaged
	}
	return token, nil
}

// readBoxToken returns the token of an open box. Tests replace it, because root
// can read every file.
var readBoxToken = func(box *os.Root) (string, error) { return readToken(box, boxToken) }

// writeToken makes a new file with the token. The whole file is on the disk
// when it ends, or there is no file.
func writeToken(root *os.Root, name, token string) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(token + "\n")
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		_ = root.Remove(name) // What is left is never read, but the disk can be full.
	}
	return err
}

// stagingOf is the folder that a box is made in. Its name does not show the
// token.
func stagingOf(token string) string { return ".staging-" + digest([]byte(token))[:16] }

// makeBox makes the box with this token, or takes the one that an earlier try
// finished. It returns the inode of the folder work. What is at the place of the
// box and has another token is an error and stays as it is.
func makeBox(root *os.Root, id, token string) (inode uint64, err error) {
	inode, err = takeBox(root, id, token)
	switch {
	case err == nil:
		return inode, nil
	case !errors.Is(err, errBoxMissing):
		return 0, &boxError{"check", err}
	}
	staging := stagingOf(token)
	if err = clearStaging(root, staging); err != nil {
		return 0, &boxError{"staging", err}
	}
	for _, step := range []struct {
		stage string
		do    func() error
	}{
		{"staging", func() error { return root.Mkdir(staging, 0750) }},
		{"token", func() error { return writeToken(root, filepath.Join(staging, boxToken), token) }},
		{"work", func() error { return makeSynced(root, filepath.Join(staging, boxWork)) }},
		{"context", func() error { return makeSynced(root, filepath.Join(staging, boxContext)) }},
		{"rename", func() error { return placeStaging(root, staging, id) }},
		{"sync", func() error { return sharedSync(syncIn(root, ".")) }},
		{"check", func() (err error) { inode, err = boxInode(root, id, token); return err }},
	} {
		if err = step.do(); err == nil {
			err = boxStep(step.stage)
		}
		if err != nil {
			return 0, &boxError{step.stage, errors.Join(err, clearStaging(root, staging))}
		}
	}
	return inode, nil
}

// takeBox returns the inode of a box that is finished. The stop of an earlier
// try can have come before its name was on the disk.
func takeBox(root *os.Root, id, token string) (uint64, error) {
	inode, err := boxInode(root, id, token)
	if err != nil {
		return 0, err
	}
	return inode, sharedSync(syncIn(root, "."))
}

// boxInode returns the inode of the folder work in the box, when the box has the
// token and both are real folders. No link counts.
func boxInode(root *os.Root, id, token string) (uint64, error) {
	box, err := openBox(root, id)
	if err != nil {
		return 0, err
	}
	defer func() { _ = box.Close() }()
	return inodeIn(box, token)
}

// openBox opens the folder with this name, which is not a link.
func openBox(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, errBoxMissing
	case err != nil:
		return nil, err
	case !info.IsDir():
		return nil, errBoxOther
	}
	box, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if err = stillAt(root, name, box); err != nil {
		_ = box.Close()
		return nil, err
	}
	return box, nil
}

// stillAt is nil when the open box is the folder with this name.
func stillAt(root *os.Root, name string, box *os.Root) error {
	opened, err := box.Stat(".")
	if err != nil {
		return err
	}
	there, err := root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errBoxMissing
	case err != nil:
		return err
	case !os.SameFile(opened, there):
		return errBoxOther
	}
	return nil
}

// inodeIn is boxInode for a box that is open.
func inodeIn(box *os.Root, token string) (uint64, error) {
	found, err := readBoxToken(box)
	switch {
	case errors.Is(err, errMarkMissing), errors.Is(err, errMarkDamaged):
		return 0, errBoxOther
	case err != nil:
		return 0, err
	case found != token:
		return 0, errBoxOther
	}
	work, err := box.Lstat(boxWork)
	switch {
	case errors.Is(err, fs.ErrNotExist), err == nil && !work.IsDir():
		return 0, errBoxOther
	case err != nil:
		return 0, err
	}
	return inodeOf(work), nil
}

// checkMadeFolder is nil when the folder of a managed project is the one that
// NightAgent made: its box has the token, and the folder has the inode.
func checkMadeFolder(p project) error {
	projects := filepath.Dir(filepath.Dir(p.Path))
	if p.Box == nil || p.Box.Inode == 0 || p.Path != filepath.Join(projects, p.ID, boxWork) {
		return errBoxOther
	}
	root, err := os.OpenRoot(projects)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	inode, err := boxInode(root, p.ID, p.Box.Token)
	if err == nil && inode != p.Box.Inode {
		err = errBoxOther
	}
	return err
}

// lookAtMadeFolder is nil when the folder of a managed project is the one that
// NightAgent made. Else it returns the state of the folder with the cause: it is
// replaced only when that is sure, and not when the look itself failed.
func lookAtMadeFolder(p project) (state string, err error) {
	err = checkMadeFolder(p)
	switch {
	case err == nil:
		return "", nil
	case errors.Is(err, errBoxOther), errors.Is(err, errBoxMissing):
		return folderReplaced, err
	}
	return folderDenied, err
}

// placeStaging gives the staged box its name. A rename would replace an empty
// folder of the user.
func placeStaging(root *os.Root, staging, id string) error {
	if err := sharedSync(syncIn(root, staging)); err != nil {
		return err
	}
	if _, err := root.Lstat(id); err == nil {
		return errBoxOther
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return root.Rename(staging, id)
}

// clearStaging removes a box that was not finished: only the names that
// NightAgent makes, and each only when nothing else is in it. So a folder with
// anything unknown stays, and that is an error.
func clearStaging(root *os.Root, staging string) error {
	info, err := root.Lstat(staging)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case !info.IsDir():
		return fmt.Errorf("%w: %s", errStagingUsed, staging)
	}
	for _, name := range []string{
		filepath.Join(staging, boxContext), filepath.Join(staging, boxWork), filepath.Join(staging, boxToken), staging,
	} {
		err := root.Remove(name)
		switch {
		case errors.Is(err, syscall.ENOTEMPTY):
			return fmt.Errorf("%w: %s", errStagingUsed, name)
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return err
		}
	}
	return nil
}

func makeSynced(root *os.Root, name string) error {
	if err := root.Mkdir(name, 0750); err != nil {
		return err
	}
	return sharedSync(syncIn(root, name))
}

// syncIn makes the names in a folder below root durable.
func syncIn(root *os.Root, name string) error {
	dir, err := root.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
