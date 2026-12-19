package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A stand-in Codex: it records its arguments, hits a limit while the marker
// file exists, and otherwise replays a recorded answer.
const standInCodex = `#!/bin/sh
for arg in "$@"; do printf '<%s>' "$arg"; done >> "$HARNESS_DIR/calls"
printf '\n' >> "$HARNESS_DIR/calls"
if [ -e "$HARNESS_DIR/limit" ]; then cat "$HARNESS_DIR/codex-limit.jsonl"; exit 1; fi
cat "$HARNESS_DIR/codex.jsonl"
`

func standIn(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"codex.jsonl", "codex-limit.jsonl"} {
		write(t, filepath.Join(dir, name), recorded(t, name))
	}
	for _, name := range names {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(standInCodex), 0700))
	}
	t.Setenv("HARNESS_DIR", dir)
	return dir
}

func calls(t *testing.T, dir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "calls"))
	must(t, err)
	return strings.Split(strings.TrimSpace(strings.ReplaceAll(string(b), "\n\n", " ")), "\n")
}

func codexSettings(t *testing.T, dir string) *settings {
	t.Helper()
	return testSettings(t, func(c config) {
		usePreset(t, c, "Codex")
		for _, key := range []string{"command", "resume_command"} {
			args := slices.Clone(c["harness"][key].([]string))
			args[0] = filepath.Join(dir, "codex")
			c["harness"][key] = args
		}
		c["harness"]["extra_args"] = []string{"--yolo"}
	})
}

func TestHarnessLimitAndResume(t *testing.T) {
	dir := standIn(t, "codex")
	write(t, filepath.Join(dir, "limit"), "")
	s := codexSettings(t, dir)
	prompts(t, s, map[string]string{"1a-work.md": "Do the work"})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { return r.Steps[0].Waits > 0 })
	must(t, os.Remove(filepath.Join(dir, "limit")))
	r := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() && r.Steps[0].Report == "ready" })
	p := r.Steps[0]
	if p.Status != "done" || p.Harness != "codex" || p.Failures != 0 {
		t.Fatalf("step: %+v", p)
	}
	seen := calls(t, dir)
	first, last := seen[0], seen[len(seen)-1]
	if !strings.HasPrefix(first, "<exec><--json><--skip-git-repo-check><--yolo><--><You are running unattended") || !strings.HasSuffix(first, "Do the work>") {
		t.Fatalf("first call: %s", first)
	}
	if !strings.HasPrefix(last, "<exec><--yolo><resume><--json><--skip-git-repo-check><--><01a28a10-cea8-7183-bd92-02956cd48b8b><Continue") {
		t.Fatalf("resumed call: %s", last)
	}
	b, err := os.ReadFile(filepath.Join(s.folder("results"), id, "1a-work.md"))
	must(t, err)
	if !strings.HasPrefix(string(b), "## Summary") {
		t.Fatalf("result: %s", b)
	}
}

func TestHarnessSpendingCapIsFinal(t *testing.T) {
	s := testSettings(t, func(c config) {
		c["harness"]["command"] = []string{"sh", "-c", `echo '{"type":"result","subtype":"error_max_budget_usd","is_error":true}'; exit 1`, "{prompt}"}
		c["budget"]["max_retries"] = 3
	})
	prompts(t, s, map[string]string{"1a-work.md": "---\nskip_report: true\n---\nDo the work"})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	p := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() }).Steps[0]
	if p.Status != "failed" || p.Attempts != 1 || p.Waits != 0 {
		t.Fatalf("spent past the user's cap: %+v", p)
	}
}

func TestHarnessWithoutResumeStartsOver(t *testing.T) {
	dir := standIn(t, "codex")
	write(t, filepath.Join(dir, "limit"), "")
	s := testSettings(t, func(c config) {
		c["harness"]["command"] = []string{filepath.Join(dir, "codex"), "{prompt}"}
		c["harness"]["resume_args"] = []string{}
	})
	prompts(t, s, map[string]string{"1a-work.md": "---\nskip_report: true\n---\nDo the work"})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { return r.Steps[0].Waits > 0 })
	must(t, os.Remove(filepath.Join(dir, "limit")))
	p := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() }).Steps[0]
	seen := calls(t, dir)
	if last := seen[len(seen)-1]; p.Status != "done" || last != "<Do the work>" {
		t.Fatalf("a new session was told to continue: %s", last)
	}
	if !slices.ContainsFunc(p.Events, func(e event) bool { return strings.Contains(e.Note, "cannot resume") }) {
		t.Fatalf("the timeline does not say why it started over: %+v", p.Events)
	}
}

func TestHarnessSwitchStartsFresh(t *testing.T) {
	dir := standIn(t, "codex", "other")
	write(t, filepath.Join(dir, "limit"), "")
	s := codexSettings(t, dir)
	prompts(t, s, map[string]string{"1a-work.md": "---\nskip_report: true\n---\nDo the work"})
	e := engineFor(t, s)
	defer e.close()
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { return r.Steps[0].Waits > 0 })
	next := cloneConfig(s.stored)
	next["harness"]["command"] = []string{filepath.Join(dir, "other"), "run", "{prompt}"}
	next["harness"]["extra_args"] = []string{}
	switched, err := effective(s.file, next)
	must(t, err)
	e.mu.Lock()
	e.s = switched
	e.mu.Unlock()
	must(t, os.Remove(filepath.Join(dir, "limit")))
	r := finish(t, e, id, func(r *run) bool { return !r.Finished.IsZero() })
	p := r.Steps[0]
	if p.Status != "done" || p.Harness != "other" {
		t.Fatalf("step: %+v", p)
	}
	seen := calls(t, dir)
	if last := seen[len(seen)-1]; last != "<run><Do the work>" {
		t.Fatalf("the new harness was given a foreign session: %s", last)
	}
	if !slices.ContainsFunc(p.Events, func(e event) bool { return strings.Contains(e.Note, "codex to other") }) {
		t.Fatalf("the timeline does not mention the switch: %+v", p.Events)
	}
}

func TestHarnessLostSessionStartsFresh(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
echo "$*" >> "$HARNESS_DIR/calls"
case "$*" in *resume*) echo "Error: no rollout found for thread id x" >&2; exit 1;; esac
cat "$HARNESS_DIR/codex.jsonl"
`
	t.Setenv("HARNESS_DIR", dir)
	write(t, filepath.Join(dir, "codex.jsonl"), recorded(t, "codex.jsonl"))
	must(t, os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0700))
	s := codexSettings(t, dir)
	// An older YAML file keeps a pattern that only knows Claude Code's message.
	s.values["budget"]["lost_session_pattern"] = "(?i)no conversation found"
	prompts(t, s, map[string]string{"1a-work.md": "---\nskip_report: true\n---\nDo the work"})
	e := engineFor(t, s)
	defer e.close()
	e.mu.Lock()
	r, err := e.trigger("manual", time.Now())
	if err == nil {
		r.Steps[0].Session, r.Steps[0].Harness = "gone", "codex"
	}
	e.mu.Unlock()
	must(t, err)
	done := finish(t, e, r.ID, func(r *run) bool { return !r.Finished.IsZero() })
	if p := done.Steps[0]; p.Status != "done" || p.Attempts != 1 || p.Session != "01a28a10-c31e-7a81-aef6-e7b9989b59e8" {
		t.Fatalf("step: %+v", p)
	}
	if _, err := os.Stat(filepath.Join(s.folder("results"), r.ID, "1a-work.md")); errors.Is(err, os.ErrNotExist) {
		t.Fatal("no result was written")
	}
}
