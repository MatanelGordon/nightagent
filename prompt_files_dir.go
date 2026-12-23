//go:build go1.25

// The module's go line is older, so this build line lets the file use os.Root,
// which every supported toolchain has. Only this file touches it.

package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
)

// Prompt files are reached one folder at a time. Each folder is opened
// relative to the handle of the one before it and must be the real folder that
// has that name, never a link. An operation through the last handle then acts
// on the folder that was checked, whatever is renamed or linked into the tree
// meanwhile.

// filesDir is an opened folder of prompt files.
type filesDir struct{ r *os.Root }

func (d *filesDir) Close() error { return d.r.Close() }

// Name is the path the folder was opened by.
func (d *filesDir) Name() string { return d.r.Name() }

// syncFilesFolder makes the names in dir durable. Tests replace it.
var syncFilesFolder = func(dir *filesDir) error {
	f, err := dir.r.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

var (
	filesRouteResolved = func() {}       // test hook: a route has opened the folder of its file
	filesWalkOpened    = func(string) {} // test hook: a walk has opened a folder
)

// openFilesTop opens root itself. notDir is the refusal for a root that is not
// a folder. A missing root is the error of os.Lstat.
func openFilesTop(root, notDir string) (*filesDir, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(root)
	if issue := checkFilesFolder(info, name, notDir); issue != nil {
		return nil, issue
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, &filesError{Why: "unreadable", Path: name}
	}
	return sameFilesFolder(dir, info, name)
}

func checkFilesFolder(info fs.FileInfo, rel, notDir string) *filesError {
	if info.Mode()&os.ModeSymlink != 0 {
		return &filesError{Why: "link", Path: rel}
	}
	if !info.IsDir() {
		return &filesError{Why: notDir, Path: rel}
	}
	return nil
}

// sameFilesFolder keeps dir only when it is the folder that info describes.
func sameFilesFolder(dir *os.Root, info fs.FileInfo, rel string) (*filesDir, error) {
	now, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, now) {
		dir.Close()
		return nil, &filesError{Why: "unreadable", Path: rel}
	}
	return &filesDir{dir}, nil
}

// openFilesChild opens the folder name inside dir, which info describes.
func openFilesChild(dir *filesDir, name string, info fs.FileInfo, rel string) (*filesDir, error) {
	child, err := dir.r.OpenRoot(name)
	if err != nil {
		return nil, &filesError{Why: "unreadable", Path: rel}
	}
	return sameFilesFolder(child, info, rel)
}

// openFilesBelow opens the folder rel below dir ("" is dir itself) as a new
// handle. With create, a missing folder is made (0750) and synced into its
// parent; made lists the folders it made, parents first.
func openFilesBelow(dir *filesDir, rel string, create bool) (*filesDir, []string, error) {
	self, err := dir.r.OpenRoot(".")
	if err != nil {
		return nil, nil, err
	}
	current := &filesDir{self}
	if rel == "" {
		return current, nil, nil
	}
	var made []string
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		name := strings.Join(parts[:i+1], "/")
		info, err := current.r.Lstat(part)
		if create && errors.Is(err, fs.ErrNotExist) {
			// The parent is synced at once, so a folder made here is durable
			// before anything is put in it.
			if err = current.r.Mkdir(part, 0750); err == nil {
				made = append(made, name)
				err = syncFilesFolder(current)
			}
			if err == nil || errors.Is(err, fs.ErrExist) {
				info, err = current.r.Lstat(part)
			}
		}
		var next *filesDir
		if err == nil {
			if issue := checkFilesFolder(info, name, "bad_name"); issue != nil {
				err = issue
			} else {
				next, err = openFilesChild(current, part, info, name)
			}
		}
		current.Close()
		if err != nil {
			return nil, made, err
		}
		current = next
	}
	return current, made, nil
}

// openFilesDir opens the folder rel below base, a configured folder.
func openFilesDir(base, rel string, create bool) (*filesDir, []string, error) {
	top, err := openFilesTop(base, "bad_name")
	if err != nil {
		return nil, nil, err
	}
	defer top.Close()
	return openFilesBelow(top, rel, create)
}

// openFilesRoot opens a files folder for a route. A missing folder is a valid
// empty one: no handle and no error.
func openFilesRoot(base, rel string) (*filesDir, error) {
	root, _, err := openFilesDir(base, rel, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return root, filesPathResult(err)
}

// openFilesParent opens the folder that holds rel and gives the last part.
func openFilesParent(root *filesDir, rel string, create bool) (*filesDir, string, []string, error) {
	if issue := checkFilesName(rel); issue != nil {
		return nil, "", nil, issue
	}
	parent := path.Dir(rel)
	if parent == "." {
		parent = ""
	}
	dir, made, err := openFilesBelow(root, parent, create)
	return dir, path.Base(rel), made, err
}

// filesEntry is what name in dir is now: nil when it does not exist, a
// refusal when it is a link or neither a regular file nor allowed as a folder.
func filesEntry(dir *filesDir, name, rel string) (fs.FileInfo, error) {
	info, err := dir.r.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	case info.Mode()&os.ModeSymlink != 0:
		return nil, &filesError{Why: "link", Path: rel}
	case !info.Mode().IsRegular():
		return nil, &filesError{Why: "bad_name", Path: rel}
	}
	return info, nil
}

// openFilesFile opens the regular file name in dir for reading. It must be the
// file that had that name when it was checked.
func openFilesFile(dir *filesDir, name, rel string) (*os.File, error) {
	info, err := filesEntry(dir, name, rel)
	if err == nil && info == nil {
		err = &fs.PathError{Op: "open", Path: rel, Err: fs.ErrNotExist}
	}
	if err != nil {
		return nil, err
	}
	f, err := dir.r.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if now, err := f.Stat(); err != nil || !os.SameFile(info, now) {
		f.Close()
		return nil, &filesError{Why: "unreadable", Path: rel}
	}
	return f, nil
}

// removeFilesEntry removes rel from the opened files folder root: a regular
// file, or with folders also an empty folder. A link is refused, never
// removed or followed.
func removeFilesEntry(root *filesDir, rel string, folders bool) error {
	dir, name, _, err := openFilesParent(root, rel, false)
	if err != nil {
		return err
	}
	defer dir.Close()
	info, err := dir.r.Lstat(name)
	switch {
	case err != nil:
		return err
	case info.Mode()&os.ModeSymlink != 0:
		return &filesError{Why: "link", Path: rel}
	case !info.Mode().IsRegular() && !(folders && info.IsDir()):
		return &filesError{Why: "bad_name", Path: rel}
	}
	filesRouteResolved()
	return dir.r.Remove(name)
}

// placeFile moves the temporary file tmp, which is in the inbox, to rel in the
// files folder of a waiting prompt, replacing a file of that name. The folders
// on the way are opened or made one at a time, never through a link. The
// rename names its target from the inbox handle, so it cannot leave the inbox,
// and the file must then be in the folder that was checked. Its folder is
// synced before success, as atomic does; tmp must be synced already.
func placeFile(inbox, folder, rel, tmp string) error {
	box, err := openFilesTop(inbox, "bad_name")
	if err != nil {
		return err
	}
	defer box.Close()
	root, _, err := openFilesBelow(box, folder, true)
	if err != nil {
		return err
	}
	defer root.Close()
	dir, name, _, err := openFilesParent(root, rel, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	if _, err := filesEntry(dir, name, rel); err != nil {
		return err
	}
	before, err := box.r.Lstat(filepath.Base(tmp))
	if err != nil {
		return err
	}
	filesRouteResolved()
	if err := box.r.Rename(filepath.Base(tmp), folder+"/"+rel); err != nil {
		// Errors of the system pass through; any other is the inbox handle
		// refusing a link that was put on the way after the check.
		var errno syscall.Errno
		if !errors.As(err, &errno) {
			return &filesError{Why: "link", Path: rel}
		}
		return err
	}
	if after, err := dir.r.Lstat(name); err != nil || !os.SameFile(before, after) {
		return &filesError{Why: "unreadable", Path: rel}
	}
	if err := syncFilesFolder(dir); err != nil {
		return fmt.Errorf("%w: %w", errUnsynced, err)
	}
	return nil
}

// walkFilesIn visits the files and folders below top, each folder after its
// children. Every folder is opened from the handle of its parent.
func walkFilesIn(top *filesDir, visit func(string, fs.FileInfo) error) error {
	var walk func(*filesDir, string) error
	walk = func(dir *filesDir, parent string) error {
		list, err := dir.r.Open(".")
		if err != nil {
			return &filesError{Why: "unreadable", Path: parent}
		}
		defer list.Close()
		filesWalkOpened(parent)
		for {
			names, err := list.Readdirnames(64)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return &filesError{Why: "unreadable", Path: parent}
			}
			for _, name := range names {
				rel := name
				if parent != "" {
					rel = parent + "/" + name
				}
				if issue := checkFilesName(rel); issue != nil {
					return issue
				}
				info, err := dir.r.Lstat(name)
				if err != nil {
					return &filesError{Why: "unreadable", Path: rel}
				}
				switch {
				case info.Mode()&os.ModeSymlink != 0:
					return &filesError{Why: "link", Path: rel}
				case info.IsDir():
					child, err := openFilesChild(dir, name, info, rel)
					if err != nil {
						return err
					}
					err = walk(child, rel)
					child.Close()
					if err != nil {
						return err
					}
				case !info.Mode().IsRegular():
					return &filesError{Why: "special", Path: rel}
				}
				if err := visit(rel, info); err != nil {
					return err
				}
			}
		}
	}
	return walk(top, "")
}
