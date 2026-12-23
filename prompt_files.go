package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"
)

const (
	filesMaxDepth = 16
	filesMaxPath  = 1024
)

type filesManifest struct {
	Count  int    `json:"count"`
	Bytes  int64  `json:"bytes"`
	Digest string `json:"digest"`
}

type filesLimits struct {
	MaxCount int
	MaxBytes int64
}

type filesError struct {
	Why   string
	Path  string
	Limit int64
}

func (e *filesError) Error() string {
	path := e.Path
	if path == "" {
		path = "."
	}
	switch e.Why {
	case "too_large":
		return fmt.Sprintf("%s: the files are larger than the %d-byte limit", path, e.Limit)
	case "too_many":
		return fmt.Sprintf("%s: the folder has more than %d files", path, e.Limit)
	case "too_deep":
		return fmt.Sprintf("%s: the path is deeper than %d levels", path, e.Limit)
	case "bad_name":
		return fmt.Sprintf("%s: the path has an invalid name", path)
	case "link":
		return fmt.Sprintf("%s: symbolic links are not allowed", path)
	case "special":
		return fmt.Sprintf("%s: only regular files and folders are allowed", path)
	default:
		return fmt.Sprintf("%s: the file could not be read without changing", path)
	}
}

type fileItem struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

type promptFilesStore interface {
	HasFiles(name string) bool
	ListFiles(ctx context.Context, name string) ([]fileItem, error)
	CopyFiles(ctx context.Context, name, to string, lim filesLimits) (*filesManifest, error)
	PutFile(ctx context.Context, name, path string, r io.Reader, max int64) error
	RemoveFiles(ctx context.Context, name, path string) error
	MoveFiles(ctx context.Context, from, to string) error
}

var (
	copyFilesFile = io.Copy
	linkFile      = os.Link
)

func limitsOf(s *settings) filesLimits {
	return filesLimits{MaxCount: s.integer("files", "max_count"), MaxBytes: int64(s.integer("files", "max_mb")) << 20}
}

func promptStem(name string) string { return outputName(name, "") }

type scannedFile struct {
	rel  string
	info fs.FileInfo
}

// Read in batches so a very large directory cannot fill memory before the
// first limit check. The same checks apply to listing, copying and cleanup.
func walkFiles(root string, visit func(string, fs.FileInfo) error) error {
	var walk func(string, fs.FileInfo) error
	walk = func(parent string, before fs.FileInfo) error {
		dir, err := os.OpenFile(filepath.Join(root, parent), os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return &filesError{Why: "unreadable", Path: parent}
		}
		defer dir.Close()
		if now, err := dir.Stat(); err != nil || !os.SameFile(before, now) {
			return &filesError{Why: "unreadable", Path: parent}
		}
		for {
			names, err := dir.Readdirnames(64)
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
				info, err := os.Lstat(filepath.Join(root, rel))
				if err != nil {
					return &filesError{Why: "unreadable", Path: rel}
				}
				switch {
				case info.Mode()&os.ModeSymlink != 0:
					return &filesError{Why: "link", Path: rel}
				case info.IsDir():
					if err := walk(rel, info); err != nil {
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
	info, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return &filesError{Why: "unreadable", Path: filepath.Base(root)}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return &filesError{Why: "link", Path: filepath.Base(root)}
	}
	if !info.IsDir() {
		return &filesError{Why: "special", Path: filepath.Base(root)}
	}
	return walk("", info)
}

func scanFiles(root string, lim filesLimits) ([]scannedFile, *filesManifest, error) {
	var files []scannedFile
	m := &filesManifest{}
	err := walkFiles(root, func(rel string, info fs.FileInfo) error {
		if info.IsDir() {
			return nil
		}
		if lim.MaxCount > 0 && m.Count >= lim.MaxCount {
			return &filesError{Why: "too_many", Path: rel, Limit: int64(lim.MaxCount)}
		}
		if lim.MaxBytes > 0 && info.Size() > lim.MaxBytes-m.Bytes {
			return &filesError{Why: "too_large", Path: rel, Limit: lim.MaxBytes}
		}
		m.Count++
		m.Bytes += info.Size()
		files = append(files, scannedFile{rel, info})
		return nil
	})
	if err != nil || m.Count == 0 {
		return nil, nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	return files, m, nil
}

func checkFilesName(rel string) *filesError {
	if len(rel) > filesMaxPath {
		return &filesError{Why: "bad_name", Path: rel, Limit: filesMaxPath}
	}
	if rel == "" || !utf8.ValidString(rel) || strings.ContainsAny(rel, "\\\x00") {
		return &filesError{Why: "bad_name", Path: rel}
	}
	parts := strings.Split(rel, "/")
	if len(parts) > filesMaxDepth {
		return &filesError{Why: "too_deep", Path: rel, Limit: filesMaxDepth}
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return &filesError{Why: "bad_name", Path: rel}
		}
	}
	return nil
}

// A read-only pass recomputes the manifest before clearing an inbox prompt.
// A copy builds the same digest from the bytes that went into staging.
func filesManifestAt(root string, lim filesLimits) (*filesManifest, error) {
	return transferFiles(root, "", lim, false)
}

func filesWalk(from, to string, lim filesLimits) (*filesManifest, error) {
	return transferFiles(from, to, lim, false)
}

func filesLink(from, to string) error {
	_, err := transferFiles(from, to, filesLimits{}, true)
	return err
}

func transferFiles(from, to string, lim filesLimits, link bool) (*filesManifest, error) {
	files, manifest, err := scanFiles(from, lim)
	if err != nil {
		return nil, err
	}
	if manifest == nil {
		if link {
			return nil, &filesError{Why: "unreadable", Path: filepath.Base(from)}
		}
		return nil, nil
	}
	keep := false
	if to != "" {
		if err := os.Mkdir(to, 0750); err != nil {
			return nil, err
		}
		defer func() {
			if !keep {
				_ = os.RemoveAll(to)
			}
		}()
	}
	hash := sha256.New()
	dirs := map[string]bool{}
	for _, item := range files {
		path, err := filesResolve(from, item.rel)
		if err != nil {
			var issue *filesError
			if errors.As(err, &issue) {
				return nil, issue
			}
			return nil, &filesError{Why: "unreadable", Path: item.rel}
		}
		target := ""
		if to != "" {
			target = filepath.Join(to, item.rel)
			// Sync each directory once, children before parents. A later
			// queue or run commit can then safely release the original.
			for dir := filepath.Dir(target); !dirs[dir]; dir = filepath.Dir(dir) {
				dirs[dir] = true
				if dir == filepath.Clean(to) {
					break
				}
			}
			if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
				return nil, err
			}
		}
		if link && linkFile(path, target) == nil {
			// A name replaced since the scan could otherwise publish a link.
			info, err := os.Lstat(target)
			if err != nil || !info.Mode().IsRegular() || !os.SameFile(item.info, info) {
				return nil, &filesError{Why: "unreadable", Path: item.rel}
			}
			continue
		}
		sum, err := copyRegular(item, path, target)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(hash, "%s\t%d\t%s\n", item.rel, item.info.Size(), sum)
	}
	paths := make([]string, 0, len(dirs))
	for dir := range dirs {
		paths = append(paths, dir)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(paths)))
	for _, dir := range paths {
		if err := syncFolder(dir); err != nil {
			return nil, err
		}
	}
	manifest.Digest = hex.EncodeToString(hash.Sum(nil))
	keep = true
	return manifest, nil
}

func copyRegular(item scannedFile, path, target string) (string, error) {
	unreadable := &filesError{Why: "unreadable", Path: item.rel}
	source, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", unreadable
	}
	defer source.Close()
	before, err := source.Stat()
	if err != nil || !before.Mode().IsRegular() || !os.SameFile(item.info, before) {
		return "", unreadable
	}
	hash := sha256.New()
	var dst io.Writer = hash
	var out *os.File
	if target != "" {
		out, err = os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0440)
		if err != nil {
			return "", err
		}
		dst = io.MultiWriter(out, hash)
	}
	written, copyErr := copyFilesFile(dst, io.LimitReader(source, item.info.Size()))
	if out != nil {
		if err = errors.Join(out.Chmod(0440), out.Sync(), out.Close()); err != nil {
			return "", err
		}
	}
	after, err := source.Stat()
	if copyErr != nil || err != nil || written != item.info.Size() || after.Size() != item.info.Size() || !after.ModTime().Equal(item.info.ModTime()) {
		return "", unreadable
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func filesList(root string, lim filesLimits) ([]fileItem, *filesManifest, error) {
	files, manifest, err := scanFiles(root, lim)
	if err != nil || manifest == nil {
		return nil, manifest, err
	}
	items := make([]fileItem, 0, len(files))
	for _, file := range files {
		items = append(items, fileItem{Path: file.rel, Bytes: file.info.Size()})
	}
	return items, manifest, nil
}

func sameFilesManifest(a, b *filesManifest) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Count == b.Count && a.Bytes == b.Bytes && a.Digest == b.Digest
}

type folderFiles struct {
	s       *settings
	rootDir string
	limits  filesLimits
	folders map[string]bool
}

func inboxFiles(s *settings) promptFilesStore {
	entries, _ := os.ReadDir(s.folder("inbox"))
	return filesFromListing(s, entries)
}

func filesFromListing(s *settings, entries []os.DirEntry) folderFiles {
	folders := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() {
			folders[entry.Name()] = true
		}
	}
	return folderFiles{s: s, folders: folders}
}

func (f folderFiles) root(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !safeName(name) || !utf8.ValidString(name) {
		return "", &filesError{Why: "bad_name", Path: name}
	}
	return filepath.Join(f.base(), filesFolder(name)), nil
}

func (f folderFiles) base() string {
	if f.rootDir != "" {
		return f.rootDir
	}
	return f.s.folder("inbox")
}

func (f folderFiles) fileLimits() filesLimits {
	if f.limits.MaxCount != 0 {
		return f.limits
	}
	return limitsOf(f.s)
}

func (f folderFiles) HasFiles(name string) bool {
	return safeName(name) && utf8.ValidString(name) && f.folders[filesFolder(name)]
}

func (f folderFiles) ListFiles(ctx context.Context, name string) ([]fileItem, error) {
	root, err := f.root(ctx, name)
	if err != nil {
		return nil, err
	}
	items, _, err := filesList(root, f.fileLimits())
	return items, err
}

func (f folderFiles) CopyFiles(ctx context.Context, name, to string, lim filesLimits) (*filesManifest, error) {
	root, err := f.root(ctx, name)
	if err != nil {
		return nil, err
	}
	return filesWalk(root, to, lim)
}

func (f folderFiles) PutFile(ctx context.Context, name, rel string, r io.Reader, max int64) error {
	root, err := f.root(ctx, name)
	if err != nil {
		return err
	}
	if issue := checkFilesName(rel); issue != nil {
		return issue
	}
	tmp, err := os.CreateTemp(f.base(), ".nightagent-upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	written, err := io.Copy(tmp, io.LimitReader(r, max+1))
	if err == nil && written > max {
		err = &filesError{Why: "too_large", Path: rel, Limit: max}
	}
	if err == nil {
		err = tmp.Chmod(0640)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	target, err := resolveFiles(root, rel, true)
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), target)
}

func (f folderFiles) RemoveFiles(ctx context.Context, name, rel string) error {
	root, err := f.root(ctx, name)
	if err != nil {
		return err
	}
	if rel != "" {
		path, err := filesResolve(root, rel)
		if err != nil {
			return err
		}
		return os.Remove(path)
	}
	// Validate the whole tree first. walkFiles visits children before parents.
	var paths []string
	if err := walkFiles(root, func(path string, _ fs.FileInfo) error {
		paths = append(paths, path)
		return nil
	}); err != nil {
		return err
	}
	for _, path := range paths {
		if err := f.RemoveFiles(ctx, name, path); err != nil {
			return err
		}
	}
	return os.Remove(root)
}

func (f folderFiles) MoveFiles(ctx context.Context, from, to string) error {
	source, err := f.root(ctx, from)
	if err != nil {
		return err
	}
	target, err := f.root(ctx, to)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(target); err == nil {
		return &fs.PathError{Op: "rename", Path: target, Err: fs.ErrExist}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, _, err := filesList(source, f.fileLimits()); err != nil {
		return err
	}
	return os.Rename(source, target)
}

func filesResolve(root, rel string) (string, error) {
	return resolveFiles(root, rel, false)
}

// Check the root as well as each child. On upload only, create missing
// directories one at a time so MkdirAll cannot follow a link on the way.
func resolveFiles(root, rel string, create bool) (string, error) {
	if issue := checkFilesName(rel); issue != nil {
		return "", issue
	}
	current, part := root, filepath.Base(root)
	parts := strings.Split(rel, "/")
	for i := 0; ; i++ {
		last := i == len(parts)
		info, err := os.Lstat(current)
		if create && errors.Is(err, fs.ErrNotExist) {
			if last {
				return current, nil
			}
			if err = os.Mkdir(current, 0750); err != nil {
				return "", err
			}
		} else if err != nil {
			return "", err
		} else if info.Mode()&os.ModeSymlink != 0 {
			return "", &filesError{Why: "link", Path: part}
		} else if !info.IsDir() && (!last || !info.Mode().IsRegular()) {
			return "", &filesError{Why: "bad_name", Path: part}
		}
		if last {
			return current, nil
		}
		current = filepath.Join(current, parts[i])
		part = strings.Join(parts[:i+1], "/")
	}
}

func noteFilesRefused(file, source string, issue *filesError) {
	data := fields{"file": file, "why": issue.Why, "err": issue.Error()}
	if issue.Path != "" {
		data["path"] = issue.Path
	}
	if issue.Limit != 0 {
		data["limit"] = issue.Limit
	}
	if source != "" {
		data["source"] = source
	}
	events.emit(promptFilesRefused, where{}, file+" stayed waiting because its files were refused: "+issue.Error(), data)
}

func invalidFiles(file, source string, err error) error {
	var issue *filesError
	if !errors.As(err, &issue) {
		return err
	}
	return filesRefusal(file, source, issue)
}

func filesRefusal(file, source string, issue *filesError) *scheduleError {
	noteFilesRefused(file, source, issue)
	answer := newScheduleError(http.StatusUnprocessableEntity, "invalid_files", "The prompt's files cannot be used: "+issue.Error())
	answer.Fields = map[string]string{"files": issue.Error()}
	return answer
}
