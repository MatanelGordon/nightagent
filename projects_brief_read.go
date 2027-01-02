package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// How a brief reads the two folders after they were checked: names, the README
// and the files of the context.

// openBriefFolder opens the checked folder at path. A link that took its place
// since then is refused.
func openBriefFolder(path string) (*os.Root, error) {
	seen, err := os.Lstat(path)
	if err != nil || !seen.IsDir() {
		return nil, errBriefMoved
	}
	root, err := os.OpenRoot(path + "/") // the slash refuses what is no folder before it is opened
	if err != nil {
		return nil, errBriefMoved
	}
	real, err := filepath.EvalSymlinks(path)
	if opened, statErr := root.Stat("."); err != nil || statErr != nil || real != path || !os.SameFile(seen, opened) {
		_ = root.Close()
		return nil, errBriefMoved
	}
	return root, nil
}

// readBriefScope reads the names of the top folder and its README. A link is
// only a name.
func readBriefScope(ctx context.Context, root *os.Root, hide hideSecrets) (briefScope, error) {
	names, err := briefNames(root, browseRead)
	if err != nil {
		return briefScope{}, err
	}
	scope := briefScope{Entries: []string{}, Readme: briefReadme(root, names, hide), Readable: true}
	for _, name := range names {
		switch {
		case ctx.Err() != nil:
			return briefScope{}, ctx.Err()
		case !shownFolder(name) || keptSecretName(name):
		case len(scope.Entries) == briefEntries:
			scope.More++
		default:
			entry := hide(name)
			if info, err := root.Lstat(name); err == nil && info.IsDir() {
				entry += "/"
			}
			scope.Entries = append(scope.Entries, entry)
		}
	}
	return scope, nil
}

// briefNames are the names in the folder, sorted, but no more than most.
func briefNames(root *os.Root, most int) ([]string, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(most)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	slices.Sort(names)
	return names, nil
}

// briefReadme is the start of the README, or "" when there is none to read.
func briefReadme(root *os.Root, names []string, hide hideSecrets) string {
	for _, readme := range []string{"readme.md", "readme.markdown", "readme.txt", "readme.rst", "readme"} {
		for _, name := range names {
			if strings.ToLower(name) != readme {
				continue
			}
			info, err := root.Lstat(name)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			head, err := readBriefFile(root, briefPath{name, info}, briefReadBytes)
			if err != nil {
				return ""
			}
			return readmeStart(head, info.Size() > int64(len(head)), hide)
		}
	}
	return ""
}

// readmeStart hides the secrets before it cuts, because half a secret is not
// recognized. cut says that head is only the start of the file.
func readmeStart(head []byte, cut bool, hide hideSecrets) string {
	head = briefLines(head, cut)
	if !plainText(head) {
		return ""
	}
	text := hide(string(head))
	if cut {
		text += "…"
	}
	if len(text) <= briefReadmeBytes {
		return text
	}
	return string(historyWholeRunes([]byte(text[:briefReadmeBytes-len("…")]))) + "…"
}

// briefLines drops the last line of head when a read cut it off, because it can
// end in half a secret. A text of one line stays.
func briefLines(head []byte, cut bool) []byte {
	if !cut {
		return head
	}
	if end := bytes.LastIndexByte(head, '\n'); end >= 0 {
		return head[:end+1]
	}
	return historyWholeRunes(head)
}

func plainText(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

// briefPath is a file or a folder below a root as it was when it was looked at.
type briefPath struct {
	path string
	info fs.FileInfo
}

// readBriefFile reads at most most bytes of a regular file. os.Root follows a
// link that stays inside, so the file that is open must be the one that was
// looked at.
func readBriefFile(root *os.Root, file briefPath, most int64) ([]byte, error) {
	f, err := root.OpenFile(file.path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe must not wait
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(file.info, info) {
		return nil, errBriefMoved
	}
	return io.ReadAll(io.LimitReader(f, most))
}

// briefWalk finds the files of a context folder. Names that begin with a dot
// are passed over. Everything else that cannot be given is counted.
type briefWalk struct {
	root    *os.Root
	names   int // how many names it may still look at
	files   []briefPath
	leftOut int
}

func readBriefContext(ctx context.Context, root *os.Root, hide hideSecrets) (briefContext, error) {
	top, err := root.Stat(".")
	if err != nil {
		return briefContext{}, err
	}
	walk := briefWalk{root: root, names: browseRead}
	// The folders nearest to the top come first, so that a big one below them
	// does not use up the names.
	for folders := []briefPath{{".", top}}; len(folders) > 0; folders = folders[1:] {
		if ctx.Err() != nil {
			return briefContext{}, ctx.Err()
		}
		below, err := walk.folder(ctx, folders[0])
		switch {
		case err != nil && folders[0].path == ".":
			return briefContext{}, err
		case err != nil:
			walk.leftOut++
		}
		folders = append(folders, below...)
	}
	return walk.read(ctx, hide)
}

// folder looks at the names in one folder and returns the folders in it.
func (w *briefWalk) folder(ctx context.Context, at briefPath) ([]briefPath, error) {
	infos, err := w.list(ctx, at)
	if err != nil {
		return nil, err
	}
	var below []briefPath
	for _, info := range infos {
		name := info.Name()
		switch {
		case strings.HasPrefix(name, "."):
		case !shownFolder(name) || keptSecretName(name):
			w.leftOut++
		case info.IsDir():
			below = append(below, briefPath{path.Join(at.path, name), info})
		case info.Mode().IsRegular():
			w.files = append(w.files, briefPath{path.Join(at.path, name), info})
		default:
			w.leftOut++
		}
	}
	return below, nil
}

// list is what is in one folder, by name. What it may not look at any more
// counts as one that is left out, and so does each name that cannot be looked
// at. The folder is opened as a folder or not at all, because the opening of a
// pipe that took its place would wait.
func (w *briefWalk) list(ctx context.Context, at briefPath) ([]fs.FileInfo, error) {
	if w.names == 0 {
		w.leftOut++
		return nil, nil
	}
	dir, err := w.root.OpenFile(at.path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	if opened, err := dir.Stat(); err != nil || !os.SameFile(at.info, opened) {
		return nil, errBriefMoved
	}
	var infos []fs.FileInfo
	looked := 0
	for looked <= w.names { // one more than it may, to know whether there are more
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		some, err := dir.Readdir(min(briefListStep, w.names+1-looked))
		infos, looked = append(infos, some...), looked+len(some)
		var failed *fs.PathError
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.As(err, &failed) && failed.Op == "fstatat" { // one name; the next read goes on behind it
			w.leftOut++
			looked++
		} else if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(infos, func(a, b fs.FileInfo) int { return strings.Compare(a.Name(), b.Name()) })
	if looked > w.names {
		infos = infos[:min(len(infos), w.names)]
		w.leftOut++
	}
	w.names -= min(looked, w.names)
	return infos, nil
}

// read gives the files that fit, those nearest to the top first. A file is
// given whole or not at all.
func (w *briefWalk) read(ctx context.Context, hide hideSecrets) (briefContext, error) {
	slices.SortFunc(w.files, func(a, b briefPath) int {
		return cmp.Or(cmp.Compare(strings.Count(a.path, "/"), strings.Count(b.path, "/")), strings.Compare(a.path, b.path))
	})
	given, room := briefContext{Files: []briefFile{}, LeftOut: w.leftOut}, briefContextBytes
	deadline, limited := ctx.Deadline()
	for i, seen := range w.files {
		if ctx.Err() != nil {
			return briefContext{}, ctx.Err()
		}
		if limited && time.Until(deadline) < folderCheckTime/2 { // what was read is worth more than no answer
			given.LeftOut += len(w.files) - i
			break
		}
		if len(given.Files) < briefContextFiles {
			if file, ok := briefFileOf(w.root, seen, room, hide); ok {
				given.Files, room = append(given.Files, file), room-len(file.Path)-len(file.Text)
				continue
			}
		}
		given.LeftOut++
	}
	return given, nil
}

// briefFileOf is the whole file, or false when it is no text, cannot be read or
// has more than room bytes, before its secrets are hidden or after that with
// its path, which can be long too.
func briefFileOf(root *os.Root, seen briefPath, room int, hide hideSecrets) (briefFile, bool) {
	if seen.info.Size() > int64(room) {
		return briefFile{}, false
	}
	b, err := readBriefFile(root, seen, int64(room)+1)
	if err != nil || len(b) > room || !plainText(b) {
		return briefFile{}, false
	}
	file := briefFile{Path: hide(seen.path), Bytes: len(b), Text: hide(string(b))}
	return file, len(file.Path)+len(file.Text) <= room
}

var (
	secretNameStarts = []string{".env", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "client_secret", "service-account", "service_account"}
	// secretNameWords are the whole name, or its part before the first dot.
	secretNameWords = []string{"credential", "credentials", "secret", "secrets", "password", "passwords", "passwd", "token", "tokens", "htpasswd", "_netrc"}
	// secretNameEndings count in the middle of a name too, as in terraform.tfstate.backup.
	secretNameEndings = []string{"pem", "key", "p8", "p12", "pfx", "jks", "keystore", "kdbx", "ppk", "asc", "gpg", "tfvars", "tfstate", "env"}
)

// keptSecretName says that a file or folder with this name often holds secrets,
// so that a brief never reads it or names it.
func keptSecretName(name string) bool {
	name = strings.TrimRight(strings.ToLower(name), "~") // the copy that an editor keeps
	parts := strings.Split(name, ".")
	return slices.ContainsFunc(secretNameStarts, func(start string) bool { return strings.HasPrefix(name, start) }) ||
		slices.Contains(secretNameWords, parts[0]) ||
		slices.ContainsFunc(parts[1:], func(ending string) bool { return slices.Contains(secretNameEndings, ending) })
}
