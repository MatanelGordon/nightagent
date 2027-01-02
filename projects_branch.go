package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unicode"
	"unicode/utf8"
)

const (
	gitHeadPrefix = "ref: refs/heads/"
	gitHeadBytes  = 1024
)

// gitHeadFile is the file that names the branch of a folder.
func gitHeadFile(folder string) string { return filepath.Join(folder, ".git", "HEAD") }

// lookAtBranches gives the branch of each folder, all looked at together and
// each for no longer than folderCheckTime. It is a look of its own after that
// at the folders, so that a .git/HEAD that does not answer leaves out the
// branch and nothing else. It is for answers only: no change of the projects
// waits for it.
func lookAtBranches(ctx context.Context, folders []string) map[string]string {
	found := make([]string, len(folders))
	var wait sync.WaitGroup
	for i, folder := range folders {
		wait.Add(1)
		go func() {
			defer wait.Done()
			found[i] = lookAtBranch(ctx, folder)
		}()
	}
	wait.Wait()
	branches := make(map[string]string, len(folders))
	for i, folder := range folders {
		branches[folder] = found[i]
	}
	return branches
}

// lookAtBranch is gitBranch for no longer than folderCheckTime, or "" when
// there is no answer in time. It shares the limit of projectLooks.
func lookAtBranch(ctx context.Context, folder string) string {
	ctx, cancel := context.WithTimeout(ctx, folderCheckTime)
	defer cancel()
	select {
	case projectLooks <- struct{}{}:
		defer func() { <-projectLooks }()
	case <-ctx.Done():
		return ""
	}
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
