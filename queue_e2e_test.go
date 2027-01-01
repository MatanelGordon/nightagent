package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"
)

func startQueueRun(t *testing.T, e *engine) string {
	t.Helper()
	response := queueCall(t, e, http.MethodPost, "/api/runs", `{}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("start answered %d: %s", response.Code, response.Body)
	}
	var started run
	if err := json.Unmarshal(response.Body.Bytes(), &started); err != nil {
		t.Fatalf("start answer is not a run: %v\n%s", err, response.Body)
	}
	return started.ID
}

func stringValues(value any) []string {
	values, _ := value.([]any)
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, fmt.Sprint(value))
	}
	return result
}

func queueEntryNamed(t *testing.T, answer map[string]any, name string) map[string]any {
	t.Helper()
	entries, ok := answer["entries"].([]any)
	if !ok {
		t.Fatalf("queue has no entries: %v", answer)
	}
	for _, value := range entries {
		entry, _ := value.(map[string]any)
		if entry["name"] == name {
			return entry
		}
	}
	t.Fatalf("queue has no %s: %v", name, answer)
	return nil
}

func TestQueueJoinEndToEnd(t *testing.T) {
	t.Run("both parents finish", func(t *testing.T) {
		s := quietSettings(t, nil)
		got := captureEvents(t)
		e := engineFor(t, s)
		t.Cleanup(e.close)

		first, firstBody := queuePost(t, e, queueUpload("plan.md", "[SLEEP:120ms] Plan", `"new_chain":true`))
		firstID := queuePostedID(t, first, firstBody)
		second, secondBody := queuePost(t, e, queueUpload("page.md", "[HTML] Build a page", `"new_chain":true`))
		secondID := queuePostedID(t, second, secondBody)
		join, joinBody := queuePost(t, e, queueUpload("merge.md", "Merge the answers", fmt.Sprintf(`"after":[%q,%q]`, firstID, secondID)))
		queuePostedID(t, join, joinBody)

		listed := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")
		if len(listed["chains"].([]any)) != 2 || len(listed["entries"].([]any)) != 3 {
			t.Fatalf("queued graph: %v", listed)
		}
		if after := stringValues(queueEntryNamed(t, listed, "merge.md")["after"]); !slices.Equal(after, []string{firstID, secondID}) {
			t.Fatalf("join parents = %v", after)
		}

		id := startQueueRun(t, e)
		r := finish(t, e, id, ended)
		plan, page, merge := r.getStep("plan.md"), r.getStep("page.md"), r.getStep("merge.md")
		if plan.Status != "done" || page.Status != "done" || merge.Status != "done" {
			t.Fatalf("join run statuses: plan=%s page=%s merge=%s", plan.Status, page.Status, merge.Status)
		}
		if merge.Started.Before(plan.Finished) || merge.Started.Before(page.Finished) {
			t.Fatalf("join started at %s before parents finished at %s and %s", merge.Started, plan.Finished, page.Finished)
		}
		if !slices.Equal(merge.After, []string{"plan.md", "page.md"}) {
			t.Fatalf("run join parents = %v", merge.After)
		}
		started := about(got, "step.started", "merge.md")
		if len(started) != 1 || !is(started[0], "resuming", false) {
			t.Fatalf("join starts: %+v", started)
		}

		session, err := os.ReadFile(filepath.Join(filepath.Dir(s.file), filepath.Base(merge.Session)))
		must(t, err)
		for _, want := range []string{
			"## Chain a — plan.md",
			"The simulated task completed successfully.",
			"## Chain b — page.md",
			"Here is the page.",
			"Merge the answers",
		} {
			if !strings.Contains(string(session), want) {
				t.Fatalf("join session lacks %q:\n%s", want, session)
			}
		}
	})

	t.Run("failed parent skips join", func(t *testing.T) {
		s := quietSettings(t, nil)
		got := captureEvents(t)
		e := engineFor(t, s)
		t.Cleanup(e.close)

		failed, failedBody := queuePost(t, e, queueUpload("fail.md", "[FAIL] Stop", `"new_chain":true`))
		failedID := queuePostedID(t, failed, failedBody)
		other, otherBody := queuePost(t, e, queueUpload("other.md", "Other work", `"new_chain":true`))
		otherID := queuePostedID(t, other, otherBody)
		join, joinBody := queuePost(t, e, queueUpload("skipped.md", "Never run", fmt.Sprintf(`"after":[%q,%q],"requires_success":true`, failedID, otherID)))
		queuePostedID(t, join, joinBody)

		id := startQueueRun(t, e)
		r := finish(t, e, id, ended)
		failedStep, otherStep, skipped := r.getStep("fail.md"), r.getStep("other.md"), r.getStep("skipped.md")
		if failedStep.Status != "failed" || otherStep.Status != "done" || skipped.Status != "skipped" || skipped.Attempts != 0 || !skipped.Started.IsZero() {
			t.Fatalf("failed join run: fail=%+v other=%+v join=%+v", failedStep, otherStep, skipped)
		}
		events := about(got, "step.skipped", "skipped.md")
		if len(events) != 1 || !is(events[0], "because", "fail.md") {
			t.Fatalf("join skip reason: %+v", events)
		}
	})
}

func previousReleaseSettings(t *testing.T) *settings {
	t.Helper()
	root := t.TempDir()
	cwd, err := os.Getwd()
	must(t, err)
	configuration := config{
		"schedule": {"days": []string{}, "stop_after": ""},
		"budget":   {"max_retries": 0},
		"harness": {
			"command":         []string{standinBinary(t, "fake-claude"), "-p", "{prompt}", "--append-system-prompt", "{night_note}"},
			"workdir":         root,
			"timeout":         "8s",
			"night_note":      filepath.Join(cwd, "templates", "night-note.txt"),
			"continue_prompt": filepath.Join(cwd, "templates", "continue.txt"),
		},
		"report":  {"url": ""},
		"folders": {"share": "share", "run_id_format": "2006-01-02_150405.000000000"},
	}
	raw, err := yaml.Marshal(configuration)
	must(t, err)
	if strings.Contains(string(raw), "schedule_by_name") {
		t.Fatal("previous-release configuration unexpectedly has folders.schedule_by_name")
	}
	file := filepath.Join(root, "nightagent.yaml")
	must(t, os.WriteFile(file, raw, 0600))
	s, err := loadSettings(file)
	must(t, err)
	if !s.flag("folders", "schedule_by_name") {
		t.Fatal("a configuration without folders.schedule_by_name did not keep by-name scheduling")
	}
	must(t, s.dirs())
	t.Setenv("FAKE_CLAUDE_STATE", root)
	return s
}

func installPreviousRun(t *testing.T, s *settings) {
	t.Helper()
	const id = "2026-12-20_1700"
	state := filepath.Join(s.folder("results"), id, ".state")
	must(t, os.MkdirAll(state, 0700))
	r := run{
		ID:       id,
		Started:  time.Date(2026, 12, 20, 17, 0, 0, 0, time.UTC),
		Finished: time.Date(2026, 12, 20, 17, 5, 0, 0, time.UTC),
		Steps:    []*step{},
	}
	raw, err := json.Marshal(r)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(state, "run.json"), raw, 0600))
}

func TestQueueImportUpgrade(t *testing.T) {
	s := previousReleaseSettings(t)
	installPreviousRun(t, s)
	scheduleFile(t, s, "1a-first.md", "First imported prompt")
	scheduleFile(t, s, "2a-second.md", "Second imported prompt")
	if _, err := os.Stat(queueDir(s)); !os.IsNotExist(err) {
		t.Fatalf("previous release already has results/.queue: %v", err)
	}

	got := captureEvents(t)
	first := engineFor(t, s)
	t.Cleanup(first.close)
	listed := queueWant(t, queueCall(t, first, http.MethodGet, "/api/queue", ""), http.StatusOK, "")
	if len(listed["entries"].([]any)) != 2 {
		t.Fatalf("upgrade queue: %v", listed)
	}
	for _, name := range []string{"1a-first.md", "2a-second.md"} {
		if entry := queueEntryNamed(t, listed, name); entry["from"] != "upgrade" {
			t.Fatalf("%s was imported as %v", name, entry["from"])
		}
	}
	imports := got.named("queue.imported")
	if len(imports) != 1 || !is(imports[0], "why", "upgrade") || !is(imports[0], "entries", 2) {
		t.Fatalf("first upgrade import events: %+v", imports)
	}
	first.close()

	second := engineFor(t, s)
	t.Cleanup(second.close)
	listed = queueWant(t, queueCall(t, second, http.MethodGet, "/api/queue", ""), http.StatusOK, "")
	if len(listed["entries"].([]any)) != 2 || len(got.named("queue.imported")) != 1 {
		t.Fatalf("restart imported again: queue=%v events=%+v", listed, got.named("queue.imported"))
	}

	id := startQueueRun(t, second)
	firstRun := finish(t, second, id, ended)
	if len(firstRun.Steps) != 2 {
		t.Fatalf("imported run has %d steps: %+v", len(firstRun.Steps), firstRun.Steps)
	}
	for _, name := range []string{"1a-first.md", "2a-second.md"} {
		p := firstRun.getStep(name)
		if p == nil || p.Status != "done" || p.Entry == "" {
			t.Fatalf("imported step %s: %+v", name, p)
		}
		if _, err := os.Stat(filepath.Join(s.folder("inbox"), name)); !os.IsNotExist(err) {
			t.Fatalf("imported inbox file %s stayed: %v", name, err)
		}
	}
	if queue := queueWant(t, queueCall(t, second, http.MethodGet, "/api/queue", ""), http.StatusOK, ""); len(queue["entries"].([]any)) != 0 {
		t.Fatalf("run did not consume queue: %v", queue)
	}

	scheduleFile(t, s, "1b-by-name.md", "Compatibility prompt")
	id = startQueueRun(t, second)
	byNameRun := finish(t, second, id, ended)
	if len(byNameRun.Steps) != 1 || byNameRun.Steps[0].Name != "1b-by-name.md" || byNameRun.Steps[0].Status != "done" || byNameRun.Steps[0].Entry != "" {
		t.Fatalf("by-name compatibility run: %+v", byNameRun.Steps)
	}
	if len(got.named("queue.imported")) != 1 {
		t.Fatalf("later start imported again: %+v", got.named("queue.imported"))
	}
}
