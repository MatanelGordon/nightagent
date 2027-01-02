package main

import (
	"context"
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

// gitHeadFile is the file that names the branch of a folder.
func gitHeadFile(folder string) string { return filepath.Join(folder, ".git", "HEAD") }

// lookAtBranch is gitBranch for no longer than folderCheckTime, or "" when
// there is no answer in time.
func lookAtBranch(ctx context.Context, folder string) string {
	ctx, cancel := context.WithTimeout(ctx, folderCheckTime)
	defer cancel()
	var branch string
	if projectChecks.answer(ctx, gitHeadFile(folder), func() error { branch = gitBranch(folder); return nil }) != nil {
		return "" // branch belongs to the look, which can still run
	}
	return branch
}

// gitBranch is the branch that the folder has checked out, read from
// .git/HEAD without the git program. It is "" when the folder has no .git
// folder (a worktree has a file), for a detached HEAD, and for anything else
// that is not as git writes it. It reads at most 1 KB of a regular file and
// does not wait for a pipe. A share can still stop it, so only lookAtBranch
// calls it.
func gitBranch(folder string) string {
	if info, err := os.Lstat(filepath.Join(folder, ".git")); err != nil || !info.IsDir() {
		return ""
	}
	file, err := os.OpenFile(gitHeadFile(folder), os.O_RDONLY|syscall.O_NONBLOCK, 0)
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
