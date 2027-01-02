package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func postRuns(t *testing.T, e *engine, body string) (int, map[string]any) {
	t.Helper()
	response := send(e, http.MethodPost, "/api/runs", body, nil)
	answer := map[string]any{}
	if strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil {
			t.Fatalf("POST /api/runs answered %d with invalid JSON: %v\n%s", response.Code, err, response.Body)
		}
	}
	return response.Code, answer
}

func historyBody(runID, step string) string {
	return fmt.Sprintf(`{"history":{"run":%q,"step":%q}}`, runID, step)
}

func TestRunImmediatelyBuildsHistoryRun(t *testing.T) {
	s := quietSettings(t, func(c config) {
		c["schedule"]["stop_after"] = "07:30"
		c["budget"]["cutoff"] = "08:00"
	})
	e := idleEngine(t, s)
	left := historyInboxPrompt(s, "1a-left.md", "Left")
	right := historyInboxPrompt(s, "1b-right.md", "Right")
	join := historyInboxPrompt(s, "2a-join.md", "Join")
	join.After = []string{left.Name, right.Name}
	oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", left, right, join)
	withQueue(t, e, queuedPrompt(71, "queued.md", "q", "upload", "", "For the next nightly run"))
	before := cloneQueue(e.queue)

	body := fmt.Sprintf(`{"history_steps":{"run":%q,"steps":["1a-left.md","1b-right.md","2a-join.md"]}}`, oldID)
	status, answer := postRuns(t, e, body)
	if status != http.StatusCreated {
		t.Fatalf("start answered %d: %v", status, answer)
	}
	if answer["behind"] != nil {
		t.Fatalf("idle start waits behind %v", answer["behind"])
	}
	e.mu.Lock()
	r := e.getRun(fmt.Sprint(answer["id"]))
	queue := cloneQueue(e.queue)
	e.mu.Unlock()
	if r == nil || r.Trigger != "rerun" || !r.Stop.IsZero() || !r.Cutoff.IsZero() {
		t.Fatalf("immediate run = %+v", r)
	}
	if !reflect.DeepEqual(queue, before) {
		t.Fatalf("queue changed from %+v to %+v", before, queue)
	}
	if len(r.Steps) != 3 || r.Steps[0].Name != "1a-left.md" || r.Steps[1].Name != "1b-right.md" || r.Steps[2].Name != "2a-join.md" {
		t.Fatalf("steps = %+v", r.Steps)
	}
	if r.Steps[0].Chain != "a" || r.Steps[1].Chain != "b" || r.Steps[2].Chain != "a" || !reflect.DeepEqual(r.Steps[2].After, []string{"1a-left.md", "1b-right.md"}) {
		t.Fatalf("history graph = %+v", r.Steps)
	}
	for _, step := range r.Steps {
		if step.RerunOf == nil || step.RerunOf.Run != oldID || step.RerunOf.Step != step.Name || step.Entry != "" {
			t.Errorf("history identity = %+v", step)
		}
	}
}

func TestRunImmediatelyPreservesHistoryDetails(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	files := t.TempDir()
	write(t, filepath.Join(files, "input.txt"), "kept input")
	manifest, err := filesManifestAt(files, limitsOf(s))
	must(t, err)
	oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", prompt{
		Name: "lab.1a-work.md", Chain: "lab.a", Slug: "work", Raw: []byte("Original"),
		Source: "lab", File: "1a-work.md", Files: manifest, FilesDir: files,
	})
	e.mu.Lock()
	e.getRun(oldID).Steps[0].Detached = true
	must(t, e.persist(e.getRun(oldID)))
	e.mu.Unlock()

	body := fmt.Sprintf(`{"history":{"run":%q,"step":"lab.1a-work.md","content":"Edited"}}`, oldID)
	status, answer := postRuns(t, e, body)
	if status != http.StatusCreated {
		t.Fatalf("edited start answered %d: %v", status, answer)
	}
	e.mu.Lock()
	r := e.getRun(fmt.Sprint(answer["id"]))
	e.mu.Unlock()
	if r == nil || len(r.Steps) != 1 {
		t.Fatalf("run = %+v", r)
	}
	step := r.Steps[0]
	if step.Name != "1a-work.md" || step.Source != "lab" || step.File != "1a-work.md" || !step.Detached || step.Files == nil || !sameFilesManifest(step.Files, manifest) {
		t.Fatalf("preserved step = %+v", step)
	}
	if step.RerunOf == nil || step.RerunOf.Run != oldID || step.RerunOf.Step != "lab.1a-work.md" || !step.RerunOf.Edited {
		t.Fatalf("rerun link = %+v", step.RerunOf)
	}
	if raw := archiveBytes(t, s, r.ID, step.Name); string(raw) != "Edited" {
		t.Fatalf("archived prompt = %q", raw)
	}
	file, err := os.ReadFile(filepath.Join(s.folder("archive"), r.ID, ".files", step.Name, "input.txt"))
	if err != nil || string(file) != "kept input" {
		t.Fatalf("archived file = %q, %v", file, err)
	}
}

func TestPostRunsErrors(t *testing.T) {
	t.Run("nothing", func(t *testing.T) {
		got := captureEvents(t)
		e := idleEngine(t, quietSettings(t, nil))
		for _, body := range []string{"{}", ""} {
			status, answer := postRuns(t, e, body)
			if status != http.StatusConflict || answer["code"] != "nothing_scheduled" || answer["error"] != "The chain is empty. Add a prompt first." || answer["retryable"] != false {
				t.Fatalf("nothing answered %d: %v", status, answer)
			}
		}
		if records := got.named("run.nothing_to_start"); len(records) != 2 {
			t.Fatalf("nothing records = %+v", records)
		}
	})

	t.Run("active", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		e.mu.Lock()
		_, err := e.createRun(time.Now(), []prompt{{Name: "active.md", Chain: "a", Raw: []byte("Active")}}, nil, nil, "manual")
		e.mu.Unlock()
		must(t, err)
		status, answer := postRuns(t, e, "{}")
		if status != http.StatusConflict || answer["code"] != "run_active" || answer["error"] != "A run is already in progress." {
			t.Fatalf("active answered %d: %v", status, answer)
		}
	})

	t.Run("busy", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		e.mu.Lock()
		e.startToken = "collecting"
		e.mu.Unlock()
		status, answer := postRuns(t, e, "{}")
		if status != http.StatusConflict || answer["code"] != "start_busy" || answer["error"] != "NightAgent is still collecting prompts. Try again in a moment." || answer["retryable"] != true {
			t.Fatalf("busy answered %d: %v", status, answer)
		}
	})

	t.Run("invalid prompt", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		raw := "---\nmodel: broken\nNo closing front matter"
		withQueue(t, e, queuedPrompt(72, "broken.md", "a", "upload", "", raw))
		issue := parsePrompt(snapshotPattern, "0broken.md", []byte(raw)).Issue
		status, answer := postRuns(t, e, "{}")
		fields, _ := answer["fields"].(map[string]any)
		want := "broken.md cannot run: " + strings.TrimSuffix(issue, ".") + "."
		if status != http.StatusConflict || answer["code"] != "invalid_prompt" || answer["error"] != want || fields["file"] == nil {
			t.Fatalf("invalid prompt answered %d: %v, want %q", status, answer, want)
		}
	})

	t.Run("history", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		status, answer := postRuns(t, e, historyBody("missing", "prompt.md"))
		if status != http.StatusNotFound || answer["code"] != "not_found" || answer["retryable"] != false {
			t.Fatalf("history error answered %d: %v", status, answer)
		}
	})

	t.Run("null history", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		status, answer := postRuns(t, e, `{"history":null}`)
		if status != http.StatusBadRequest || answer["code"] != "invalid_request" || len(e.runs) != 0 {
			t.Fatalf("null history answered %d: %v, runs %d", status, answer, len(e.runs))
		}
	})
}

func TestRunImmediatelyFailureIsAtomic(t *testing.T) {
	t.Run("cleanup leftover is recorded", func(t *testing.T) {
		got := captureEvents(t)
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		realSave := saveNewRun
		saveNewRun = func(*engine, *run) error { return errors.New("storage detail") }
		t.Cleanup(func() { saveNewRun = realSave })
		realRemove := removeFolder
		removeFolder = func(path string) error {
			if filepath.Dir(path) == s.folder("archive") {
				return errors.New("the archive is locked")
			}
			return realRemove(path)
		}
		t.Cleanup(func() { removeFolder = realRemove })

		status, answer := postRuns(t, e, `{"name":"work.md","content":"Work"}`)
		if status != http.StatusInternalServerError || answer["code"] != "start_failed" {
			t.Fatalf("failed start answered %d: %v", status, answer)
		}
		refused := got.named("run.not_started")
		if len(refused) != 1 || !is(refused[0], "trigger", "immediate") || !is(refused[0], "reason", "error") || !is(refused[0], "err", "storage detail") {
			t.Fatalf("not started: %+v", refused)
		}
		leftover := textList(refused[0].Data["leftover"])
		if len(leftover) != 1 || filepath.Dir(leftover[0]) != s.folder("archive") {
			t.Fatalf("leftover: %+v", refused[0].Data)
		}
	})

	t.Run("save", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(s, "1a-work.md", "Work"))
		before := runFolderEntries(t, s)
		realSave := saveNewRun
		saveNewRun = func(*engine, *run) error { return errors.New("storage detail") }
		t.Cleanup(func() { saveNewRun = realSave })
		status, answer := postRuns(t, e, historyBody(oldID, "1a-work.md"))
		if status != http.StatusInternalServerError || answer["code"] != "start_failed" || answer["error"] != "The run could not start. The Activity page has the details." || strings.Contains(fmt.Sprint(answer), "storage detail") {
			t.Fatalf("failed save answered %d: %v", status, answer)
		}
		if after := runFolderEntries(t, s); !reflect.DeepEqual(after, before) {
			t.Fatalf("failed start left folders: before %v, after %v", before, after)
		}
	})

	t.Run("missing copy", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(s, "1a-work.md", "Work"))
		must(t, os.Remove(filepath.Join(s.folder("archive"), oldID, "1a-work.md")))
		status, answer := postRuns(t, e, historyBody(oldID, "1a-work.md"))
		if status != http.StatusGone || answer["code"] != "prompt_missing" || len(e.runs) != 1 {
			t.Fatalf("missing copy answered %d: %v, runs %d", status, answer, len(e.runs))
		}
	})

	t.Run("damaged copy", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(s, "1a-work.md", "Work"))
		copy := filepath.Join(s.folder("archive"), oldID, "1a-work.md")
		must(t, os.Remove(copy))
		must(t, os.Mkdir(copy, 0750))
		status, answer := postRuns(t, e, historyBody(oldID, "1a-work.md"))
		if status != http.StatusGone || answer["code"] != "prompt_missing" || len(e.runs) != 1 {
			t.Fatalf("damaged copy answered %d: %v, runs %d", status, answer, len(e.runs))
		}
	})

	t.Run("damaged files", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		files := t.TempDir()
		write(t, filepath.Join(files, "input.txt"), "input")
		manifest, err := filesManifestAt(files, limitsOf(s))
		must(t, err)
		oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", prompt{Name: "1a-work.md", Chain: "a", Raw: []byte("Work"), Files: manifest, FilesDir: files})
		must(t, os.RemoveAll(filepath.Join(s.folder("archive"), oldID, ".files", "1a-work.md")))
		status, answer := postRuns(t, e, historyBody(oldID, "1a-work.md"))
		if status != http.StatusUnprocessableEntity || answer["code"] != "invalid_files" || len(e.runs) != 1 {
			t.Fatalf("damaged files answered %d: %v, runs %d", status, answer, len(e.runs))
		}
	})
}

func runFolderEntries(t *testing.T, s *settings) map[string][]string {
	t.Helper()
	result := map[string][]string{}
	for _, key := range runFolders {
		entries, err := os.ReadDir(s.folder(key))
		must(t, err)
		for _, entry := range entries {
			result[key] = append(result[key], entry.Name())
		}
	}
	return result
}

// TestRunImmediatelyKeepsRequiresSuccess: a step that History runs again at
// once keeps its requires_success as it does when it is added to the chain. A
// step of a run from before the key has none: it keeps the rule of then.
func TestRunImmediatelyKeepsRequiresSuccess(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	first := historyInboxPrompt(s, "1a-first.md", "First")
	plain := historyInboxPrompt(s, "2a-plain.md", "Plain")
	plain.After = []string{first.Name}
	old := historyInboxPrompt(s, "3a-old.md", "Old")
	old.After = []string{plain.Name}
	strict := historyInboxPrompt(s, "4a-strict.md", "Strict")
	strict.After, strict.RequiresSuccess = []string{old.Name}, true
	oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", first, plain, old, strict)
	e.mu.Lock()
	e.getRun(oldID).Steps[2].RequiresSuccess = nil
	must(t, e.persist(e.getRun(oldID)))
	e.mu.Unlock()

	body := fmt.Sprintf(`{"history_steps":{"run":%q,"steps":["1a-first.md","2a-plain.md","3a-old.md","4a-strict.md"]}}`, oldID)
	status, answer := postRuns(t, e, body)
	if status != http.StatusCreated {
		t.Fatalf("start answered %d: %v", status, answer)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(fmt.Sprint(answer["id"]))
	if r == nil || len(r.Steps) != 4 {
		t.Fatalf("run = %+v", r)
	}
	for i, want := range []bool{false, false, true, true} {
		if p := r.Steps[i]; p.RequiresSuccess == nil || *p.RequiresSuccess != want {
			t.Errorf("requires_success of %s = %v, want %v", p.Name, p.RequiresSuccess, want)
		}
	}
}
