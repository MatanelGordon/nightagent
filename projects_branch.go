package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

const (
	gitHeadPrefix = "ref: refs/heads/"
	gitHeadBytes  = 1024
)

// projectFacts is what a look at the folder of a project found.
type projectFacts struct {
	folderFacts
	branch string // "" when there is none to show
}

// gitBranch is the branch that the folder has checked out, read from
// .git/HEAD without the git program. It is "" when the folder has no .git
// folder (a worktree has a file), for a detached HEAD, and for anything else
// that is not as git writes it. It reads at most 1 KB of a regular file and
// does not wait for a pipe, so it cannot hang on its own. Run it inside a look
// that has a time limit: a share can still stop it.
func gitBranch(folder string) string {
	git := filepath.Join(folder, ".git")
	if info, err := os.Lstat(git); err != nil || !info.IsDir() {
		return ""
	}
	file, err := os.OpenFile(filepath.Join(git, "HEAD"), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	text, err := io.ReadAll(io.LimitReader(file, gitHeadBytes+1))
	if err != nil || len(text) > gitHeadBytes {
		return ""
	}
	name, found := strings.CutPrefix(strings.TrimSuffix(string(text), "\n"), gitHeadPrefix)
	if !found || name == "" || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return ""
	}
	return name
}
