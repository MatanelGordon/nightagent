package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// gitError is a Git command that failed, named by its first word.
type gitError struct {
	command string
	err     error
}

func (e *gitError) Error() string { return e.err.Error() }
func (e *gitError) Unwrap() error { return e.err }

// failedGit names the Git command behind an error, or is empty.
func failedGit(err error) string {
	var failure *gitError
	if errors.As(err, &failure) {
		return failure.command
	}
	return ""
}

// git runs one Git command and returns its output. Its error keeps only what
// Git wrote to standard error, never the output, which can hold a patch.
func git(ctx context.Context, s *settings, dir string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, s.str("chains", "git_command"), append([]string{"-C", dir}, args...)...)
	var reason strings.Builder
	command.Stderr = &reason
	start := time.Now()
	b, err := command.Output()
	events.emit(gitCommand, where{}, fmt.Sprintf("git %s ran", args[0]), fields{"command": args[0], "duration_ms": time.Since(start).Milliseconds(), "ok": err == nil})
	if err != nil {
		return "", &gitError{args[0], fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(reason.String()))}
	}
	return strings.TrimSpace(string(b)), nil
}

type worktreeInfo struct{ Repo, Path, Branch string }

func prepareWorktree(ctx context.Context, s *settings, id, chain string, o overrides) (string, string, string, error) {
	repo := o.Repo
	if repo == "" {
		repo = s.str("chains", "repo")
	}
	if repo == "" {
		dir := o.Workdir
		if dir == "" {
			dir = s.str("harness", "workdir")
		}
		return s.path(dir), "", "", nil
	}
	repo = s.path(repo)
	if !safeName(chain) {
		return "", "", "", fmt.Errorf("chain is not a safe worktree name")
	}
	root := filepath.Join(s.folder("worktrees"), id)
	if err := os.MkdirAll(root, 0750); err != nil {
		return "", "", "", err
	}
	dir := filepath.Join(root, chain)
	branch := strings.NewReplacer("{date}", id, "{run_id}", id, "{chain}", chain).Replace(s.str("chains", "branch_pattern"))
	if s.flag("chains", "never_push") {
		hooks := filepath.Join(s.folder("worktrees"), ".no-push")
		if err := os.MkdirAll(hooks, 0750); err != nil {
			return "", "", "", err
		}
		if err := atomic(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\necho 'NightAgent: pushes disabled' >&2\nexit 1\n"), 0750); err != nil {
			return "", "", "", err
		}
	}
	metadata := filepath.Join(root, "."+chain+".json")
	b, _ := json.Marshal(worktreeInfo{repo, dir, branch})
	existing, err := os.ReadFile(metadata)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", "", "", fmt.Errorf("read the worktree of chain %s: %w", chain, err)
	}
	if err == nil && string(existing) != string(b) {
		return "", "", "", errors.New("worktree configuration changed for this chain")
	}
	if err := atomic(metadata, b, 0600); err != nil {
		return "", "", "", err
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); errors.Is(err, os.ErrNotExist) {
		if _, err = git(ctx, s, repo, "worktree", "add", "-b", branch, dir, s.str("chains", "base_branch")); err != nil {
			return "", branch, repo, err
		}
		events.emit(worktreeCreated, where{Run: id}, fmt.Sprintf("Chain %s got the worktree %s on the branch %s", chain, dir, branch), fields{"chain": chain, "repo": repo, "branch": branch, "path": dir})
	} else if err != nil {
		return "", branch, repo, err
	}
	workdir := dir
	if o.Workdir != "" {
		if filepath.IsAbs(o.Workdir) {
			return "", branch, repo, errors.New("repo workdir must be relative to the worktree")
		}
		workdir = filepath.Join(dir, o.Workdir)
		rel, err := filepath.Rel(dir, workdir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return "", branch, repo, errors.New("workdir escapes worktree")
		}
	}
	return workdir, branch, repo, nil
}

// The most worktrees that worktree.kept lists.
const maxKeptWorktrees = 20

// cleanup removes the worktrees of runs that finished more than
// chains.cleanup_days ago. One record says how many went, one which stayed.
func (e *engine) cleanup(now time.Time) {
	days := e.s.integer("chains", "cleanup_days")
	if days == 0 {
		return
	}
	removed := 0
	var kept []map[string]string
	var first error
	for _, r := range e.runs {
		if r.Finished.IsZero() || r.Finished.After(now.AddDate(0, 0, -days)) {
			continue
		}
		root := filepath.Join(e.s.folder("worktrees"), r.ID)
		files, _ := filepath.Glob(filepath.Join(root, ".*.json")) // the pattern is valid
		stayed := len(kept)
		for _, file := range files {
			path, command, err := removeWorktree(e.s, file)
			if err != nil {
				kept = append(kept, map[string]string{"path": path, "git": command, "err": err.Error()})
				first = firstError(first, err)
				continue
			}
			removed++
		}
		if err := os.Remove(root); err != nil && !errors.Is(err, os.ErrNotExist) && len(kept) == stayed {
			kept = append(kept, map[string]string{"path": root, "git": "", "err": err.Error()})
			first = firstError(first, err)
		}
	}
	if removed > 0 {
		events.emit(worktreeCleaned, where{}, fmt.Sprintf("%d old worktrees were removed", removed), fields{"removed": removed})
	}
	if len(kept) > 0 {
		events.emit(worktreeKept, where{}, fmt.Sprintf("%d old worktrees could not be removed", len(kept)), fields{"count": len(kept), "kept": kept[:min(len(kept), maxKeptWorktrees)], "err": first})
	}
}

// removeWorktree removes the worktree that a metadata file names, then the
// file. It returns the path and the Git command that failed.
func removeWorktree(s *settings, metadata string) (path, command string, err error) {
	b, err := os.ReadFile(metadata)
	if err != nil {
		return metadata, "", err
	}
	var info worktreeInfo
	if err = json.Unmarshal(b, &info); err != nil {
		return metadata, "", fmt.Errorf("read %s: %w", metadata, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err = git(ctx, s, info.Repo, "worktree", "remove", info.Path); err != nil {
		return info.Path, "worktree", err
	}
	return info.Path, "", os.Remove(metadata)
}
