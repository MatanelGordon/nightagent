package main

import (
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

func directRun(t *testing.T, e *engine, answer map[string]any) *run {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(fmt.Sprint(answer["id"]))
	if r == nil {
		t.Fatalf("direct start returned no run: %v", answer)
	}
	return r
}

func queueStagingFolders(t *testing.T, s *settings) []string {
	t.Helper()
	entries, err := os.ReadDir(queueDir(s))
	must(t, err)
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".staging-") {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestPostRunsContent(t *testing.T) {
	s := quietSettings(t, func(c config) {
		c["schedule"]["stop_after"] = "07:30"
		c["budget"]["cutoff"] = "08:00"
	})
	e := idleEngine(t, s)
	withQueue(t, e, queuedPrompt(91, "nightly.md", "a", "upload", "", "Later"))
	before := mustRead(t, queuePath(s))

	status, answer := postRuns(t, e, `{"name":"work.md","content":"# Work"}`)
	if status != http.StatusCreated || answer["behind"] != nil {
		t.Fatalf("content start answered %d: %v", status, answer)
	}
	r := directRun(t, e, answer)
	if r.Trigger != "immediate" || !r.Stop.IsZero() || !r.Cutoff.IsZero() || len(r.Steps) != 1 {
		t.Fatalf("content run = %+v", r)
	}
	step := r.Steps[0]
	if step.Name != "work.md" || step.Source != "" || step.File != "" || step.Entry != "" || step.RerunOf != nil {
		t.Fatalf("content step = %+v", step)
	}
	if raw := archiveBytes(t, s, r.ID, step.Name); string(raw) != "# Work" {
		t.Fatalf("archived content = %q", raw)
	}
	if after := mustRead(t, queuePath(s)); !reflect.DeepEqual(after, before) {
		t.Fatal("content start changed the queue")
	}
}

func TestPostRunsWaitingFile(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	e := idleEngine(t, s)
	withQueue(t, e, queuedPrompt(92, "nightly.md", "a", "upload", "", "Later"))
	queueBefore := mustRead(t, queuePath(s))
	promptPath := filepath.Join(s.folder("inbox"), "waiting.md")
	write(t, promptPath, "Waiting")
	files := filepath.Join(s.folder("inbox"), "waiting.files")
	must(t, os.Mkdir(files, 0750))
	write(t, filepath.Join(files, "input.txt"), "input")

	status, answer := postRuns(t, e, `{"source":"","file":"waiting.md","name":"renamed.md"}`)
	if status != http.StatusCreated {
		t.Fatalf("waiting start answered %d: %v", status, answer)
	}
	r := directRun(t, e, answer)
	step := r.Steps[0]
	if r.Trigger != "immediate" || step.Name != "renamed.md" || step.Source != "" || step.File != "waiting.md" || step.Files == nil {
		t.Fatalf("waiting run = %+v", r)
	}
	if raw := mustRead(t, promptPath); string(raw) != "Waiting" {
		t.Fatalf("waiting prompt changed to %q", raw)
	}
	if raw := mustRead(t, filepath.Join(files, "input.txt")); string(raw) != "input" {
		t.Fatalf("waiting file changed to %q", raw)
	}
	if raw := mustRead(t, filepath.Join(s.folder("archive"), r.ID, ".files", step.Name, "input.txt")); string(raw) != "input" {
		t.Fatalf("archived file = %q", raw)
	}
	if after := mustRead(t, queuePath(s)); !reflect.DeepEqual(after, queueBefore) {
		t.Fatal("waiting start changed the queue")
	}
}

func TestPostRunsWaitingFileFromSource(t *testing.T) {
	root, inbox := sharedInbox(t, map[string]string{"1a-work.md": "Work"})
	must(t, os.Mkdir(filepath.Join(root, "outputs"), 0750))
	files := filepath.Join(inbox, "1a-work.files")
	must(t, os.Mkdir(files, 0750))
	write(t, filepath.Join(files, "data.txt"), "data")
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	config := sourceConfig{
		ID: "team", Kind: "folder", Enabled: true, ScheduleByName: true, Snapshot: "move", Timeout: time.Second,
		Fields: map[string]any{"path": root, "inbox": "inbox", "outputs": "outputs"},
	}
	src, err := openFolderSource(config, sourceEnv{Settings: s, StateDir: filepath.Join(s.folder("results"), ".sources", "team")})
	must(t, err)
	e := withSources(t, s, src)

	status, answer := postRuns(t, e, `{"source":"team","file":"1a-work.md"}`)
	if status != http.StatusCreated {
		t.Fatalf("folder start answered %d: %v", status, answer)
	}
	r := directRun(t, e, answer)
	step := r.Steps[0]
	if step.Source != "team" || step.File != "1a-work.md" || step.Files == nil {
		t.Fatalf("folder step = %+v", step)
	}
	if raw := mustRead(t, filepath.Join(s.folder("archive"), r.ID, ".files", step.Name, "data.txt")); string(raw) != "data" {
		t.Fatalf("archived source file = %q", raw)
	}
	if raw := mustRead(t, filepath.Join(inbox, "1a-work.md")); string(raw) != "Work" {
		t.Fatalf("source prompt changed to %q", raw)
	}

	e.mu.Lock()
	step.Status, step.Finished, r.Finished = "done", time.Now(), time.Now()
	e.queuePublish(step)
	must(t, e.persist(r))
	write(t, filepath.Join(s.folder("results"), r.ID, outputName(step.Name, ".md")), "answer")
	e.dispatchPublish(time.Now())
	e.mu.Unlock()
	e.tasks.Wait()
	published := filepath.Join(root, "outputs", "results", r.ID, outputName(step.Name, ".md"))
	if raw := mustRead(t, published); string(raw) != "answer" {
		t.Fatalf("published answer = %q", raw)
	}
}

func TestPostRunsWaitingFileFromS3(t *testing.T) {
	fake := newFakeS3(t)
	fake.put("team/inbox/work.md", "Work")
	fake.put("team/inbox/work.files/data.txt", "data")
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	opened, err := openS3Source(testS3Config(fake), sourceEnv{Settings: s, StateDir: t.TempDir()})
	must(t, err)
	e := withSources(t, s, opened)

	status, answer := postRuns(t, e, `{"source":"bucket","file":"work.md"}`)
	if status != http.StatusCreated {
		t.Fatalf("S3 start answered %d: %v", status, answer)
	}
	r := directRun(t, e, answer)
	step := r.Steps[0]
	if step.Source != "bucket" || step.File != "work.md" || step.Files == nil {
		t.Fatalf("S3 step = %+v", step)
	}
	if raw := mustRead(t, filepath.Join(s.folder("archive"), r.ID, ".files", step.Name, "data.txt")); string(raw) != "data" {
		t.Fatalf("archived S3 file = %q", raw)
	}
	if got := fake.all("team/inbox/"); !strings.Contains(strings.Join(got, " "), "work.md=Work") {
		t.Fatalf("S3 waiting objects changed: %v", got)
	}
}

func TestPostRunsInvalidOrigins(t *testing.T) {
	tests := []struct {
		name, body, code string
	}{
		{"two origins", `{"name":"both.md","content":"Both","file":"waiting.md"}`, "invalid_request"},
		{"source without file", `{"source":"team"}`, "invalid_request"},
		{"bad content name", `{"name":"../bad.md","content":"Bad"}`, "invalid_request"},
		{"bad file name", `{"source":"","file":"../bad.md"}`, "invalid_request"},
		{"after", `{"name":"work.md","content":"Work","after":["one"]}`, "invalid_request"},
		{"new chain", `{"name":"work.md","content":"Work","new_chain":true}`, "invalid_request"},
		{"dry run", `{"name":"work.md","content":"Work","dry_run":true}`, "invalid_request"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := idleEngine(t, quietSettings(t, nil))
			status, answer := postRuns(t, e, test.body)
			if status != http.StatusBadRequest || answer["code"] != test.code || len(e.runs) != 0 {
				t.Fatalf("invalid start answered %d: %v, runs %d", status, answer, len(e.runs))
			}
		})
	}
}

func TestPostRunsWaitingFileRunsAgainByName(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = true })
	e := idleEngine(t, s)
	path := filepath.Join(s.folder("inbox"), "1a-work.md")
	write(t, path, "Work")
	status, answer := postRuns(t, e, `{"source":"","file":"1a-work.md"}`)
	if status != http.StatusCreated {
		t.Fatalf("direct start answered %d: %v", status, answer)
	}
	direct := directRun(t, e, answer)
	e.mu.Lock()
	direct.Steps[0].Status, direct.Steps[0].Finished, direct.Finished = "done", time.Now(), time.Now()
	must(t, e.persist(direct))
	next, err := e.trigger("manual", time.Now().Add(time.Minute))
	e.mu.Unlock()
	must(t, err)
	if len(next.Steps) != 1 || next.Steps[0].File != "1a-work.md" {
		t.Fatalf("later by-name run = %+v", next)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("later by-name start left the waiting prompt: %v", err)
	}
}

func TestPostRunsImmediateEvents(t *testing.T) {
	got := captureEvents(t)
	e := idleEngine(t, quietSettings(t, nil))
	status, answer := postRuns(t, e, `{"name":"work.md","content":"Work"}`)
	if status != http.StatusCreated {
		t.Fatalf("immediate start answered %d: %v", status, answer)
	}
	started := runRecord(t, got, "run.started", fmt.Sprint(answer["id"]))
	if !is(started, "trigger", "immediate") {
		t.Fatalf("started record = %+v", started)
	}
	status, _ = postRuns(t, e, `{"name":"broken.md","content":"---\nmodel: broken"}`)
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("invalid immediate start answered %d", status)
	}
	refused := got.named("run.not_started")
	if len(refused) != 1 || !is(refused[0], "trigger", "immediate") {
		t.Fatalf("not started records = %+v", refused)
	}
}

func TestDirectStartInvalidPromptEventFile(t *testing.T) {
	const invalid = "---\nmodel: broken"
	for _, origin := range []string{"upload", "waiting", "history", "selection"} {
		t.Run(origin, func(t *testing.T) {
			got := captureEvents(t)
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			file, body := origin+".md", ""
			switch origin {
			case "upload":
				body = `{"name":"upload.md","content":"---\nmodel: broken"}`
			case "waiting":
				write(t, filepath.Join(s.folder("inbox"), file), invalid)
				body = `{"source":"","file":"waiting.md"}`
			case "history":
				oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(s, file, "Work"))
				body = fmt.Sprintf(`{"history":{"run":%q,"step":%q,"content":%q}}`, oldID, file, invalid)
			case "selection":
				oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(s, "good.md", "Work"), historyInboxPrompt(s, file, "Work"))
				write(t, filepath.Join(s.folder("archive"), oldID, file), invalid)
				body = fmt.Sprintf(`{"history_steps":{"run":%q,"steps":["good.md",%q]}}`, oldID, file)
			}

			status, _ := postRuns(t, e, body)
			refused := got.named("run.not_started")
			if status != http.StatusUnprocessableEntity || len(refused) != 1 || !is(refused[0], "reason", "invalid_prompt") || !is(refused[0], "file", file) {
				t.Fatalf("invalid %s answered %d and recorded %+v", origin, status, refused)
			}
			if strings.Contains(fmt.Sprint(refused[0].Data), invalid) {
				t.Fatalf("record contains prompt content: %+v", refused[0])
			}
		})
	}
}

func TestPostRunsInvalidWaitingPrompt(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	write(t, filepath.Join(s.folder("inbox"), "broken.md"), "---\nmodel: broken\nNo closing front matter")
	status, answer := postRuns(t, e, `{"source":"","file":"broken.md"}`)
	fields, _ := answer["fields"].(map[string]any)
	if status != http.StatusUnprocessableEntity || answer["code"] != "invalid_prompt" || fields["file"] == nil || len(e.runs) != 0 {
		t.Fatalf("invalid waiting prompt answered %d: %v, runs %d", status, answer, len(e.runs))
	}
}

func TestPostRunsWaitingFailureCleanup(t *testing.T) {
	t.Run("changed while staged", func(t *testing.T) {
		for _, change := range []string{"prompt", "files"} {
			t.Run(change, func(t *testing.T) {
				s := quietSettings(t, nil)
				e := idleEngine(t, s)
				prompt := filepath.Join(s.folder("inbox"), "work.md")
				write(t, prompt, "Work")
				files := filepath.Join(s.folder("inbox"), "work.files")
				must(t, os.Mkdir(files, 0750))
				write(t, filepath.Join(files, "one.txt"), "one")
				original := queueFilesStaged
				t.Cleanup(func() { queueFilesStaged = original })
				queueFilesStaged = func() {
					if change == "prompt" {
						write(t, prompt, "Changed prompt")
					} else {
						write(t, filepath.Join(files, "two.txt"), "two")
					}
				}
				status, answer := postRuns(t, e, `{"source":"","file":"work.md"}`)
				if status != http.StatusBadRequest || answer["code"] != "invalid_request" || len(e.runs) != 0 {
					t.Fatalf("changed %s answered %d: %v, runs %d", change, status, answer, len(e.runs))
				}
				if staged := queueStagingFolders(t, s); len(staged) != 0 {
					t.Fatalf("changed %s left staging folders %v", change, staged)
				}
			})
		}
	})

	t.Run("failed save", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		prompt := filepath.Join(s.folder("inbox"), "work.md")
		write(t, prompt, "Work")
		files := filepath.Join(s.folder("inbox"), "work.files")
		must(t, os.Mkdir(files, 0750))
		write(t, filepath.Join(files, "one.txt"), "one")
		before := runFolderEntries(t, s)
		realSave := saveNewRun
		saveNewRun = func(*engine, *run) error { return errors.New("storage detail") }
		t.Cleanup(func() { saveNewRun = realSave })
		status, answer := postRuns(t, e, `{"source":"","file":"work.md"}`)
		if status != http.StatusInternalServerError || answer["code"] != "start_failed" || len(e.runs) != 0 {
			t.Fatalf("failed save answered %d: %v, runs %d", status, answer, len(e.runs))
		}
		if after := runFolderEntries(t, s); !reflect.DeepEqual(after, before) {
			t.Fatalf("failed start left run folders: before %v, after %v", before, after)
		}
		if staged := queueStagingFolders(t, s); len(staged) != 0 {
			t.Fatalf("failed start left staging folders %v", staged)
		}
		if raw := mustRead(t, prompt); string(raw) != "Work" {
			t.Fatalf("failed start changed waiting prompt to %q", raw)
		}
	})
}

func TestPostRunsWaitingSourceFailures(t *testing.T) {
	t.Run("gone", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		status, answer := postRuns(t, e, `{"source":"gone","file":"work.md"}`)
		if status != http.StatusConflict || answer["code"] != "source_gone" || len(e.runs) != 0 {
			t.Fatalf("gone source answered %d: %v", status, answer)
		}
	})

	t.Run("does not answer", func(t *testing.T) {
		s := quietSettings(t, nil)
		src := newMemorySource(sourceConfig{ID: "slow", Kind: "memory", Enabled: true, Timeout: 20 * time.Millisecond})
		src.prompts["work.md"] = []byte("Work")
		hold, reached := make(chan struct{}), make(chan struct{}, 1)
		src.slow, src.reached = hold, reached
		e := withSources(t, s, src)
		done := make(chan struct {
			status int
			answer map[string]any
		}, 1)
		go func() {
			status, answer := postRuns(t, e, `{"source":"slow","file":"work.md"}`)
			done <- struct {
				status int
				answer map[string]any
			}{status, answer}
		}()
		select {
		case <-reached:
		case <-time.After(2 * time.Second):
			t.Fatal("direct start did not read the source")
		}
		if !e.mu.TryLock() {
			t.Fatal("direct start holds the engine lock while reading the source")
		}
		e.mu.Unlock()
		select {
		case got := <-done:
			if got.status != http.StatusServiceUnavailable || got.answer["code"] != "source_unavailable" || len(e.runs) != 0 {
				t.Fatalf("slow source answered %d: %v", got.status, got.answer)
			}
		case <-time.After(2 * time.Second):
			close(hold)
			t.Fatal("direct start did not honor the source timeout")
		}
	})
}

func TestPostRunsImmediateWaitsBehindActive(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	e.mu.Lock()
	active, err := e.createRun(time.Now().Add(-time.Minute), []prompt{{Name: "active.md", Chain: "a", Raw: []byte("Active")}}, nil, nil, "manual")
	must(t, err)
	active.Paused = true
	must(t, e.persist(active))
	e.mu.Unlock()

	status, answer := postRuns(t, e, `{"name":"work.md","content":"Work"}`)
	if status != http.StatusCreated || answer["behind"] != active.ID {
		t.Fatalf("waiting immediate start answered %d: %v", status, answer)
	}
	waiting := directRun(t, e, answer)
	e.mu.Lock()
	if e.slotOwner() != active || waiting.Steps[0].Status != "queued" {
		e.mu.Unlock()
		t.Fatalf("slot owner %v, waiting %+v", e.slotOwner(), waiting)
	}
	active.Steps[0].Status, active.Finished = "done", time.Now()
	must(t, e.persist(active))
	e.dispatch(time.Now())
	started := waiting.Steps[0].Status != "queued"
	e.mu.Unlock()
	if !started {
		t.Fatal("waiting immediate run did not start after the older run finished")
	}
	e.tasks.Wait()
}

// TestChainWaitsForImmediate: while a run that was started directly is
// unfinished, the chain starts nothing and keeps its prompts.
func TestChainWaitsForImmediate(t *testing.T) {
	e, s := chainEngine(t, nil)
	status, answer := postRuns(t, e, `{"name":"work.md","content":"Work"}`)
	if status != http.StatusCreated {
		t.Fatalf("immediate start answered %d: %v", status, answer)
	}
	immediate := directRun(t, e, answer)
	immediate.Paused = true
	addToChain(t, e, 1, "night.md")
	chainTick(e, saturday(s, "00:01:00"))
	if len(e.runs) != 1 || e.slotOwner() != immediate || len(e.queue.Entries) != 1 {
		t.Fatalf("%d runs, owner %+v, %d prompts in the chain", len(e.runs), e.slotOwner(), len(e.queue.Entries))
	}
	endRun(t, e, saturday(s, "00:02:00"))
	chainTick(e, saturday(s, "00:02:00"))
	wantChainRuns(t, e, 2, "night.md")
}

func TestDefaultSourceIsInbox(t *testing.T) {
	s := quietSettings(t, nil)
	config, ok := s.sourceNamed(defaultSourceID)
	if !ok || config.Name != "Inbox" {
		t.Fatalf("default source = %+v, %t", config, ok)
	}

	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, "sources:\n  - id: default\n    name: My prompts\n")
	s, err := loadSettings(file)
	must(t, err)
	config, ok = s.sourceNamed(defaultSourceID)
	if !ok || config.Name != "My prompts" {
		t.Fatalf("named default source = %+v, %t", config, ok)
	}
}
