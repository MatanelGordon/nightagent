package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// NightAgent works for a whole machine, not for one Git repository (D11). A
// setting of the Git support still loads and is warned about, {branch} is only
// a name, and nothing runs Git.

// removedCases are the settings that were removed, each with the lines that set
// it in the configuration file and the value its environment variable gets.
var removedCases = []struct{ key, yaml, env, value string }{
	{"chains.repo", "chains:\n  repo: /srv/app\n", "NIGHTAGENT_CHAINS_REPO", "/x"},
	{"chains.base_branch", "chains:\n  base_branch: main\n", "NIGHTAGENT_CHAINS_BASE_BRANCH", "main"},
	{"chains.git_command", "chains:\n  git_command: /usr/bin/git\n", "NIGHTAGENT_CHAINS_GIT_COMMAND", "/usr/bin/git"},
	{"chains.never_push", "chains:\n  never_push: false\n", "NIGHTAGENT_CHAINS_NEVER_PUSH", "false"},
	{"chains.cleanup_days", "chains:\n  cleanup_days: 7\n", "NIGHTAGENT_CHAINS_CLEANUP_DAYS", "7"},
	{"folders.worktrees", "folders:\n  worktrees: wt\n", "NIGHTAGENT_FOLDERS_WORKTREES", "wt"},
}

func TestRemovedSettingsStillLoad(t *testing.T) {
	for _, c := range removedCases {
		t.Run(c.key, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "nightagent.yaml")
			write(t, path, c.yaml)
			s, err := loadSettings(path)
			must(t, err)
			section, key, _ := strings.Cut(c.key, ".")
			if _, ok := s.values[section][key]; ok {
				t.Errorf("%s is still a setting", c.key)
			}
			if _, ok := s.stored[section][key]; ok {
				t.Errorf("%s would be saved again", c.key)
			}
			if len(s.removed) != 1 || s.removed[0] != (removedKey{Key: c.key, Source: "file"}) {
				t.Errorf("removed: %+v", s.removed)
			}
		})
	}
}

func TestRemovedEnvironmentStillLoads(t *testing.T) {
	for _, c := range removedCases {
		t.Run(c.env, func(t *testing.T) {
			t.Setenv(c.env, c.value)
			s, err := loadSettings(filepath.Join(t.TempDir(), "missing.yaml"))
			must(t, err)
			if len(s.removed) != 1 || s.removed[0] != (removedKey{Key: c.key, Source: "environment", Name: c.env}) {
				t.Errorf("removed: %+v", s.removed)
			}
		})
	}
}

func TestRemovedKeysAreDroppedOnSave(t *testing.T) {
	var all strings.Builder
	for _, section := range []string{"chains", "folders"} {
		all.WriteString(section + ":\n")
		for _, c := range removedCases {
			if strings.HasPrefix(c.key, section+".") {
				all.WriteString(strings.Split(c.yaml, "\n")[1] + "\n")
			}
		}
	}
	path := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, path, all.String()+"schedule:\n  timezone: UTC\n")
	s, err := loadSettings(path)
	must(t, err)
	if len(s.removed) != len(removedCases) {
		t.Fatalf("removed: %+v", s.removed)
	}
	must(t, s.dirs())
	e := idleEngine(t, s)
	if response := send(e, "PUT", "/api/settings", `{"schedule":{"timezone":"Asia/Jerusalem"},"chains":{"max_parallel_chains":3}}`, nil); response.Code != 200 {
		t.Fatalf("save: %d %s", response.Code, response.Body)
	}
	saved, err := os.ReadFile(path)
	must(t, err)
	for _, c := range removedCases {
		_, key, _ := strings.Cut(c.key, ".")
		if strings.Contains(string(saved), key+":") {
			t.Errorf("%s is still in the saved file:\n%s", c.key, saved)
		}
	}
	again, err := loadSettings(path)
	must(t, err)
	if len(again.removed) != 0 || again.integer("chains", "max_parallel_chains") != 3 {
		t.Errorf("after the save: %+v, %d at once", again.removed, again.integer("chains", "max_parallel_chains"))
	}
}

// removedWarnings starts an engine over a configuration file and returns the
// settings.key_removed records of its start.
func removedWarnings(t *testing.T, got *capturedEvents, file string) []record {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nightagent.yaml")
	if file != "" {
		write(t, path, file)
	}
	s, err := loadSettings(path)
	must(t, err)
	must(t, s.dirs())
	e := idleEngine(t, s)
	e.started("", "started")
	return got.named("settings.key_removed")
}

var _ = addEventCases(
	eventCase{event: "settings.key_removed", variant: "file", cause: func(t *testing.T, got *capturedEvents) {
		var file strings.Builder
		file.WriteString("chains:\n  repo: /srv/app\n  base_branch: main\n  git_command: git\n  never_push: true\n  cleanup_days: 3\nfolders:\n  worktrees: wt\n")
		found := removedWarnings(t, got, file.String())
		if len(found) != len(removedCases) {
			t.Fatalf("%d records, want one for each of the %d removed settings: %+v", len(found), len(removedCases), found)
		}
		seen := map[string]bool{}
		for _, r := range found {
			key := r.Data["key"].(string)
			if seen[key] || !is(r, "source", "file") || !lacks(r, "name") || r.Level != "warn" || !strings.Contains(r.Message, key) {
				t.Errorf("record: %+v", r)
			}
			seen[key] = true
		}
		for _, c := range removedCases {
			if !seen[c.key] {
				t.Errorf("no warning names %s", c.key)
			}
		}
	}},
	eventCase{event: "settings.key_removed", variant: "environment", cause: func(t *testing.T, got *capturedEvents) {
		t.Setenv("NIGHTAGENT_CHAINS_REPO", "/x")
		found := removedWarnings(t, got, "")
		if len(found) != 1 || !is(found[0], "key", "chains.repo") || !is(found[0], "source", "environment") || !is(found[0], "name", "NIGHTAGENT_CHAINS_REPO") {
			t.Fatalf("records: %+v", found)
		}
	}},
	eventCase{event: "settings.key_removed", variant: "prompt", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "---\nrepo: /x\n---\nWork", "2a-next.md": "Next"})
		finish(t, e, id, func(r *run) bool { return ended(r) })
		found := got.named("settings.key_removed")
		if len(found) != 1 || found[0].Run != id || found[0].Step != "1a-work.md" || !is(found[0], "key", "repo") || !is(found[0], "source", "prompt") || !is(found[0], "name", "1a-work.md") {
			t.Fatalf("records: %+v", found)
		}
		if r := e.getRun(id); r.getStep("1a-work.md").Status != "done" {
			t.Errorf("the prompt with repo: did not run: %+v", r.getStep("1a-work.md"))
		}
	}},
)

// An empty or null repo is still a use of the removed option (Review R2.1).
func TestEmptyRepoIsWarned(t *testing.T) {
	for _, front := range []string{"repo: \"\"", "repo:", "repo: null"} {
		_, options, issue := parseMarkdown([]byte("---\n" + front + "\n---\nWork"))
		if issue != "" {
			t.Fatalf("%s: %q", front, issue)
		}
		if found := removedInPrompt(prompt{Name: "1a-x.md", Options: options}); len(found) != 1 {
			t.Errorf("%s: removed %+v", front, found)
		}
	}
	_, options, _ := parseMarkdown([]byte("---\nmodel: m\n---\nWork"))
	if found := removedInPrompt(prompt{Options: options}); len(found) != 0 {
		t.Errorf("no repo, yet removed %+v", found)
	}
}

func TestPromptWithRepoIsValid(t *testing.T) {
	_, options, issue := parseMarkdown([]byte("---\nrepo: /srv/app\nmodel: m\n---\nWork"))
	if issue != "" || options.Model != "m" {
		t.Fatalf("issue %q, options %+v", issue, options)
	}
	if b, _ := json.Marshal(options); strings.Contains(string(b), "repo") {
		t.Errorf("the run record would keep repo: %s", b)
	}
	// Steps of one chain no longer have to agree on a repository.
	s := testSettings(t, nil)
	prompts(t, s, map[string]string{"1a-one.md": "---\nrepo: /srv/one\n---\nOne", "2a-two.md": "---\nrepo: /srv/two\n---\nTwo"})
	items, err := scanPrompts(s, s.folder("inbox"))
	must(t, err)
	for _, p := range items {
		if p.Issue != "" {
			t.Errorf("%s: %s", p.Name, p.Issue)
		}
	}
}

func TestBranchNames(t *testing.T) {
	s := testSettings(t, func(c config) { c["chains"]["branch_pattern"] = "wip/{date}/{run_id}-{chain}" })
	if got := branchName(s, "2026-12-22_1700", "b"); got != "wip/2026-12-22_1700/2026-12-22_1700-b" {
		t.Errorf("branch: %s", got)
	}
	if got := withBranch("on {branch} and {branch}", "x", true); got != "on x and x" {
		t.Errorf("filled: %s", got)
	}
	if got := withBranch("on {branch}", "", false); got != "on {branch}" {
		t.Errorf("no run: %s", got)
	}
	// In a run an empty pattern means an empty name, so the placeholder goes.
	if got := withBranch("on [{branch}]", "", true); got != "on []" {
		t.Errorf("empty name: %s", got)
	}
	// A prompt that is not part of a run, such as the harness test, keeps its words.
	args, err := commandArgs(s, prompt{Body: "stay on {branch}"}, "")
	must(t, err)
	if !strings.Contains(strings.Join(args, " "), "stay on {branch}") {
		t.Errorf("args: %v", args)
	}
}

// echoing is a harness that writes the prompt and the night note it got.
const echoing = `#!/bin/sh
printf '%s|%s\n' "$1" "$2" >> "$ECHO_FILE"
echo "Done"
`

func TestBranchInPromptAndNightNote(t *testing.T) {
	dir := t.TempDir()
	harness, note, out := filepath.Join(dir, "echoing"), filepath.Join(dir, "note.txt"), filepath.Join(dir, "got.txt")
	write(t, note, "Use {branch} for commits.")
	must(t, os.WriteFile(harness, []byte(echoing), 0700))
	t.Setenv("ECHO_FILE", out)
	s := quietSettings(t, func(c config) {
		c["harness"]["command"] = []string{harness, "{prompt}", "{night_note}"}
		c["harness"]["night_note"] = note
		c["chains"]["branch_pattern"] = "night/{date}/chain-{chain}"
	})
	e, id := startNight(t, s, map[string]string{"1a-work.md": "Work on {branch}.", "1b-other.md": "Other on {branch}."})
	finish(t, e, id, ended)
	b, err := os.ReadFile(out)
	must(t, err)
	got := string(b)
	for _, chain := range []string{"a", "b"} {
		branch := "night/" + id + "/chain-" + chain
		if !strings.Contains(got, branch+".|Use "+branch+" for commits.") {
			t.Errorf("chain %s: the prompt and the note lack %s:\n%s", chain, branch, got)
		}
	}
	if strings.Contains(got, "{branch}") {
		t.Errorf("a placeholder stayed:\n%s", got)
	}
}

func TestNoGitIsNeeded(t *testing.T) {
	s := testSettings(t, func(c config) { c["report"]["url"] = "" }) // no model to reach
	t.Setenv("PATH", t.TempDir())                                    // there is no git, and no other program either
	claudeDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir) // not the settings of whoever runs the test
	var failed error
	output := captureOutput(t, func() { failed = doctor(context.Background(), s) })
	if failed != nil {
		t.Errorf("doctor fails without Git: %v\n%s", failed, output)
	}
	if strings.Contains(strings.ToLower(strings.ReplaceAll(output, claudeDir, "")), "git") {
		t.Errorf("doctor talks about Git:\n%s", output)
	}
	diagnosed := captureOutput(t, func() { must(t, diagnostics(s)) })
	var result struct{ Executables map[string]string }
	must(t, json.Unmarshal([]byte(diagnosed), &result))
	if _, ok := result.Executables["git"]; ok {
		t.Errorf("diagnostics list Git: %v", result.Executables)
	}
}

// TestOldRunRecords: a run from before, with the branch, the commits, the start
// commit, the diff and the repository of its options, still loads and shows.
func TestOldRunRecords(t *testing.T) {
	s := testSettings(t, nil)
	id := "2026-12-01_1700"
	r := run{ID: id, Started: time.Now(), Finished: time.Now()}
	r.Steps = append(r.Steps, &step{Name: "1a-work.md", Chain: "a", Slug: "work", Status: "done", Branch: "night/old/chain-a", Commits: "abc123 Make a file", StartCommit: "def456", Diff: "1\t0\tmade.txt"})
	must(t, os.MkdirAll(filepath.Join(s.folder("results"), id, ".state"), 0750))
	must(t, os.MkdirAll(filepath.Join(s.folder("responses"), id), 0750))
	write(t, filepath.Join(s.folder("results"), id, "1a-work.md"), "Done.")
	write(t, filepath.Join(s.folder("results"), id, "1a-work.diff"), "+made\n")
	must(t, (&engine{s: s}).persist(&r))
	// The options of the old record name the repository.
	statePath := filepath.Join(s.folder("results"), id, ".state", "run.json")
	b, err := os.ReadFile(statePath)
	must(t, err)
	var raw map[string]any
	must(t, json.Unmarshal(b, &raw))
	raw["steps"].([]any)[0].(map[string]any)["options"] = map[string]any{"repo": "/srv/app", "model": "m"}
	b, err = json.Marshal(raw)
	must(t, err)
	write(t, statePath, string(b))

	e := engineFor(t, s)
	t.Cleanup(e.close)
	for path, want := range map[string]string{
		"/api/runs/" + id:                  "night/old/chain-a",
		"/api/status":                      id,
		"/results/" + id + "/1a-work.diff": "+made",
		"/results/" + id + "/1a-work.md":   "Done.",
	} {
		response := send(e, "GET", path, "", nil)
		if response.Code != 200 || !strings.Contains(response.Body.String(), want) {
			t.Errorf("%s: %d %s", path, response.Code, response.Body)
		}
	}
	locked(e, id, func(r *run) {
		p := r.getStep("1a-work.md")
		if p.Commits != "abc123 Make a file" || p.Diff == "" || p.StartCommit != "def456" || p.Options.Model != "m" {
			t.Errorf("the old step lost its fields: %+v", p)
		}
	})
}
