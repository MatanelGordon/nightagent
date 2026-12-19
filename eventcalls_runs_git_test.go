package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 4. Worktrees and Git

// testRepo makes a repository with one commit beside the settings.
func testRepo(t *testing.T, s *settings) string {
	t.Helper()
	repo := filepath.Join(filepath.Dir(s.file), "repo")
	must(t, os.Mkdir(repo, 0750))
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-q", "--allow-empty", "-m", "Initial"}} {
		command := exec.Command("git", args...)
		command.Dir = repo
		if b, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
	}
	return repo
}

// committing is a harness that commits one new file and answers.
const committing = `#!/bin/sh
sleep 0.2
echo change > made.txt
git add made.txt && git -c user.name=Night -c user.email=night@example.invalid commit -qm "Make a file" >/dev/null 2>&1
echo "Committed one file"
`

// gitShim is Git that fails for the subcommand in FAIL_GIT and is Git otherwise.
const gitShim = `#!/bin/sh
if [ "$3" = "$FAIL_GIT" ]; then echo "fatal: $3 failed on purpose" >&2; exit 128; fi
exec git "$@"
`

// patchShim is Git that prints a line of the patch and then fails.
const patchShim = `#!/bin/sh
if [ "$3" = diff ] && [ "$4" = --no-ext-diff ]; then printf '+password = "PATCH-CONTENT-LINE"\n'; echo "fatal: cannot read one file" >&2; exit 128; fi
exec git "$@"
`

// repoSettings run steps in worktrees of a new repository, with a harness that
// commits a file and Git that fails for the subcommand failing names.
func repoSettings(t *testing.T, failing string) *settings {
	t.Helper()
	t.Setenv("FAIL_GIT", failing)
	return shimmedRepo(t, gitShim)
}

// shimmedRepo is repoSettings with this script in place of Git.
func shimmedRepo(t *testing.T, script string) *settings {
	t.Helper()
	dir := t.TempDir()
	harness, shim := filepath.Join(dir, "commit"), filepath.Join(dir, "git")
	must(t, os.WriteFile(harness, []byte(committing), 0700))
	must(t, os.WriteFile(shim, []byte(script), 0700))
	s := quietSettings(t, func(c config) {
		c["harness"]["command"] = []string{harness, "{prompt}"}
		c["chains"]["git_command"] = shim
	})
	s.values["chains"]["repo"] = testRepo(t, s)
	return s
}

// diffFailed runs one committing step whose Git fails for a subcommand.
func diffFailed(failing, command string) func(t *testing.T, got *capturedEvents) {
	return func(t *testing.T, got *capturedEvents) {
		s := repoSettings(t, failing)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		if failing == "" {
			patch := filepath.Join(s.folder("results"), id, "1a-work.diff")
			must(t, os.MkdirAll(patch, 0750))
			write(t, filepath.Join(patch, "keep"), "a folder in place of the patch")
		}
		if r := finish(t, e, id, ended); r.Steps[0].Status != "done" {
			t.Fatalf("step: %+v", r.Steps[0])
		}
		if failed := oneAbout(t, got, "step.diff_failed", "1a-work.md"); !is(failed, "command", command) {
			t.Fatalf("diff failed: %+v", failed)
		}
	}
}

var _ = addEventCases(
	eventCase{event: "step.done", variant: "with a repository", cause: func(t *testing.T, got *capturedEvents) {
		s := repoSettings(t, "")
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		finish(t, e, id, ended)
		if done := oneAbout(t, got, "step.done", "1a-work.md"); !is(done, "commits", 1) || !is(done, "files_changed", 1) || !is(done, "answer_bytes", len("Committed one file")) {
			t.Fatalf("done: %+v", done)
		}
	}},
	eventCase{event: "step.diff_failed", variant: "rev-parse", cause: diffFailed("rev-parse", "rev-parse")},
	eventCase{event: "step.diff_failed", variant: "log", cause: diffFailed("log", "log")},
	eventCase{event: "step.diff_failed", variant: "diff", cause: diffFailed("diff", "diff")},
	eventCase{event: "step.diff_failed", variant: "save", cause: diffFailed("", "save")},
	eventCase{event: "step.diff_failed", variant: "patch printed before the failure", cause: func(t *testing.T, got *capturedEvents) {
		// Only the reason that Git gave on standard error may be kept, never the patch (6.3, rule 4).
		s := shimmedRepo(t, patchShim)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		finish(t, e, id, ended)
		failed := oneAbout(t, got, "step.diff_failed", "1a-work.md")
		if text := fieldText(failed.Data["err"]); strings.Contains(text, "PATCH-CONTENT-LINE") || !strings.Contains(text, "cannot read one file") || !is(failed, "command", "diff") {
			t.Fatalf("diff failed: %+v", failed)
		}
	}},
	eventCase{event: "worktree.created", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		repo := testRepo(t, s)
		s.values["chains"]["repo"] = repo
		e, id := startNight(t, s, map[string]string{"1a-first.md": "First", "2a-second.md": "Second"})
		finish(t, e, id, ended)
		created := got.named("worktree.created")
		if len(created) != 1 || created[0].Run != id || !is(created[0], "chain", "a") || !is(created[0], "repo", repo) || !is(created[0], "path", filepath.Join(s.folder("worktrees"), id, "a")) || !strings.Contains(fmt.Sprint(created[0].Data["branch"]), "chain-a") {
			t.Fatalf("created: %+v", created)
		}
	}},
	eventCase{event: "worktree.cleaned", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["chains"]["cleanup_days"] = 1 })
		repo := testRepo(t, s)
		e := idleEngine(t, s)
		now := time.Now()
		path, _, _, err := prepareWorktree(context.Background(), s, "old", "a", overrides{Repo: repo})
		must(t, err)
		e.mu.Lock()
		e.runs = append(e.runs, &run{ID: "old", Finished: now.AddDate(0, 0, -2)})
		e.cleanup(now)
		e.cleanup(now)
		e.mu.Unlock()
		if cleaned := got.named("worktree.cleaned"); len(cleaned) != 1 || !is(cleaned[0], "removed", 1) {
			t.Fatalf("cleaned: %+v", cleaned)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("the worktree is still there")
		}
	}},
	eventCase{event: "worktree.kept", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["chains"]["cleanup_days"] = 1 })
		repo := testRepo(t, s)
		e := idleEngine(t, s)
		now := time.Now()
		dirty, _, _, err := prepareWorktree(context.Background(), s, "old", "a", overrides{Repo: repo})
		must(t, err)
		write(t, filepath.Join(dirty, "uncommitted.txt"), "work in progress")
		broken, _, _, err := prepareWorktree(context.Background(), s, "old", "b", overrides{Repo: repo})
		must(t, err)
		metadata := filepath.Join(s.folder("worktrees"), "old", ".b.json")
		write(t, metadata, "{")
		e.mu.Lock()
		e.runs = append(e.runs, &run{ID: "old", Finished: now.AddDate(0, 0, -2)})
		e.cleanup(now)
		e.mu.Unlock()
		kept := got.named("worktree.kept")
		if len(kept) != 1 || !is(kept[0], "count", 2) || len(got.named("worktree.cleaned")) > 0 {
			t.Fatalf("kept: %+v", kept)
		}
		text := fmt.Sprint(kept[0].Data["kept"])
		if !strings.Contains(text, dirty) || !strings.Contains(text, metadata) || !strings.Contains(text, "worktree") {
			t.Fatalf("kept: %s", text)
		}
		for _, path := range []string{dirty, broken} {
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("a kept worktree went: %v", err)
			}
		}
	}},
	eventCase{event: "git.command", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["logs"]["level"] = "debug" })
		repo := testRepo(t, s)
		s.values["chains"]["repo"] = repo
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		finish(t, e, id, ended)
		if _, err := git(context.Background(), s, repo, "rev-parse", "no-such-ref"); err == nil {
			t.Fatal("a missing ref was found")
		}
		commands := got.named("git.command")
		seen := map[string]bool{}
		for _, r := range commands {
			seen[fmt.Sprint(r.Data["command"], " ", r.Data["ok"])] = true
			if strings.Contains(fmt.Sprint(r.Data), "HEAD") || strings.Contains(fmt.Sprint(r.Data), repo) || r.Data["duration_ms"] == nil {
				t.Fatalf("more than the first word: %+v", r)
			}
		}
		for _, want := range []string{"worktree true", "rev-parse true", "log true", "diff true", "rev-parse false"} {
			if !seen[want] {
				t.Errorf("no %s in %v", want, seen)
			}
		}
	}},
)
