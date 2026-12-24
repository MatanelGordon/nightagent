package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestQueueStart(t *testing.T) {
	t.Run("by name on", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-run.md", "Run")
		e := idleEngine(t, s)
		e.mu.Lock()
		r, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		if err != nil || len(r.Steps) != 1 || r.Steps[0].Name != "1a-run.md" {
			t.Fatalf("by-name run: %#v, %v", r, err)
		}
	})

	t.Run("empty", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		scheduleFile(t, s, "waiting.md", "Wait")
		e := idleEngine(t, s)
		got := captureEvents(t)
		e.mu.Lock()
		_, err := e.trigger("manual", time.Now())
		e.mu.Unlock()
		var start *startError
		if !errors.As(err, &start) || start.Reason != "nothing" || !strings.Contains(err.Error(), "no runnable prompts: nothing is scheduled") {
			t.Fatalf("empty start: %#v", err)
		}
		records := got.named("run.nothing_to_start")
		if len(records) != 1 || !is(records[0], "waiting", 1) {
			t.Fatalf("nothing event: %+v", records)
		}
	})

	t.Run("off", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		scheduleFile(t, s, "1a-wait.md", "Wait")
		e := idleEngine(t, s)
		e.mu.Lock()
		_, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		if err == nil {
			t.Fatal("waiting file ran with by-name off")
		}
		if _, err := os.Stat(filepath.Join(s.folder("inbox"), "1a-wait.md")); err != nil {
			t.Fatal("waiting file was removed")
		}
	})

	t.Run("merge", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-same.md", "Inbox first")
		scheduleFile(t, s, "2a-next.md", "Inbox next")
		e := idleEngine(t, s)
		queued := queuedPrompt(1, "1a-same.md", "a", "upload", "", "Queued")
		withQueue(t, e, queued)
		e.mu.Lock()
		r, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		must(t, err)
		if len(r.Steps) != 3 {
			t.Fatalf("steps: %+v", r.Steps)
		}
		if r.Steps[0].Entry != queued.entry.ID || r.Steps[0].Chain != "a" || r.Steps[1].Chain != "b" || r.Steps[1].Name != "1a-same-2.md" || !slices.Equal(r.Steps[2].After, []string{"1a-same-2.md"}) {
			t.Fatalf("merged run: %+v", r.Steps)
		}
		if len(e.queue.Entries) != 0 {
			t.Fatalf("taken queue: %+v", e.queue.Entries)
		}
	})

	t.Run("holds", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-held.md", "Same")
		e := idleEngine(t, s)
		queued := queuedPrompt(2, "held.md", "a", "source", "1a-held.md", "Same")
		withQueue(t, e, queued)
		e.mu.Lock()
		r, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		must(t, err)
		if len(r.Steps) != 1 || r.Steps[0].Entry != queued.entry.ID {
			t.Fatalf("held file ran twice: %+v", r.Steps)
		}
		if _, err := os.Stat(filepath.Join(s.folder("inbox"), "1a-held.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("taken source file stayed: %v", err)
		}
	})

	t.Run("same source changed", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-held.md", "New")
		e := idleEngine(t, s)
		queued := queuedPrompt(3, "1a-held.md", "a", "source", "1a-held.md", "Old")
		withQueue(t, e, queued)
		e.mu.Lock()
		r, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		must(t, err)
		if len(r.Steps) != 2 || r.Steps[1].Name != "1a-held-2.md" {
			t.Fatalf("changed source was not a second prompt: %+v", r.Steps)
		}
	})

	t.Run("names", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-name.md", "Waiting")
		e := idleEngine(t, s)
		withQueue(t, e,
			queuedPrompt(31, "1a-name.md", "a", "upload", "", "One"),
			queuedPrompt(32, "1a-name-2.md", "b", "upload", "", "Two"),
		)
		e.mu.Lock()
		r, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		must(t, err)
		if r.Steps[2].Name != "1a-name-3.md" || r.Steps[2].File != "1a-name.md" {
			t.Fatalf("name conflict: %+v", r.Steps[2])
		}
	})

	t.Run("names in another case", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-report.md", "Waiting")
		e := idleEngine(t, s)
		withQueue(t, e, queuedPrompt(39, "1a-Report.MD", "a", "upload", "", "Queued"))
		e.mu.Lock()
		r, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		must(t, err)
		if len(r.Steps) != 2 || r.Steps[1].Name != "1a-report-2.md" || r.Steps[1].File != "1a-report.md" {
			t.Fatalf("a by-name step kept a queued name in another case: %+v", r.Steps)
		}
		if outputName(r.Steps[0].Name, ".md") == outputName(r.Steps[1].Name, ".md") {
			t.Fatalf("both steps answer into %s", outputName(r.Steps[0].Name, ".md"))
		}
	})

	t.Run("lanes", func(t *testing.T) {
		s := quietSettings(t, nil)
		scheduleFile(t, s, "1a-first.md", "First")
		scheduleFile(t, s, "2a-second.md", "Second")
		e := idleEngine(t, s)
		withQueue(t, e, queuedPrompt(33, "queued.md", "a", "upload", "", "Queued"))
		e.mu.Lock()
		r, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		must(t, err)
		if r.Steps[1].Chain != "b" || r.Steps[2].Chain != "b" || !slices.Equal(r.Steps[2].After, []string{r.Steps[1].Name}) {
			t.Fatalf("lane conflict: %+v", r.Steps)
		}
	})

	t.Run("take", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		item := queuedPrompt(34, "take.md", "a", "upload", "", "Take")
		withQueue(t, e, item)
		e.mu.Lock()
		_, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		must(t, err)
		if len(e.queue.Entries) != 0 {
			t.Fatalf("queue still has %+v", e.queue.Entries)
		}
		if _, err := os.Stat(filepath.Join(queueDir(s), item.entry.ID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("taken folder stayed: %v", err)
		}
	})

	t.Run("durable before take", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		item := queuedPrompt(36, "only-copy.md", "a", "upload", "", "The only copy")
		withQueue(t, e, item)
		sync := syncRunFolder
		t.Cleanup(func() { syncRunFolder = sync })
		var synced []string
		syncRunFolder = func(dir string) error {
			if committed, _ := filepath.Glob(filepath.Join(s.folder("results"), "*", ".state", "run.json")); len(committed) > 0 {
				t.Errorf("%s was synced after run.json committed the run", dir)
			}
			synced = append(synced, dir)
			return sync(dir)
		}
		r := startQueuedNight(t, e)
		for _, dir := range []string{s.folder("archive"), s.folder("results"), filepath.Join(s.folder("results"), r.ID), s.folder("responses")} {
			if !slices.Contains(synced, dir) {
				t.Errorf("%s was not synced before the queue let go of its prompt; synced %v", dir, synced)
			}
		}
	})

	t.Run("sync fails", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		item := queuedPrompt(37, "kept.md", "a", "upload", "", "Kept in the queue")
		withQueue(t, e, item)
		sync := syncRunFolder
		t.Cleanup(func() { syncRunFolder = sync })
		syncRunFolder = func(dir string) error {
			if dir == s.folder("archive") {
				return errors.New("input/output error")
			}
			return sync(dir)
		}
		e.mu.Lock()
		_, err := e.trigger("manual", time.Now())
		e.mu.Unlock()
		if err == nil {
			t.Fatal("a start whose archive could not be synced committed its run")
		}
		if len(e.queue.Entries) != 1 || len(e.runs) != 0 {
			t.Fatalf("queue %+v, runs %d", e.queue.Entries, len(e.runs))
		}
		if kept, err := os.ReadFile(filepath.Join(queueDir(s), item.entry.ID, "prompt.md")); err != nil || string(kept) != string(item.raw) {
			t.Fatalf("queued copy %q (%v)", kept, err)
		}
	})

	t.Run("crash after commit", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		item := queuedPrompt(35, "committed.md", "a", "upload", "", "Committed")
		withQueue(t, e, item)
		_, err := e.createRun(time.Now(), []prompt{{Name: item.entry.Name, Chain: "a", Entry: item.entry.ID, Raw: item.raw}}, nil, nil, "manual")
		must(t, err)
		e.close()
		e, err = newEngine(s)
		must(t, err)
		t.Cleanup(e.close)
		if len(e.queue.Entries) != 0 {
			t.Fatalf("restart did not drop committed entry: %+v", e.queue.Entries)
		}
	})

	t.Run("keep", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["snapshot"] = "keep" })
		scheduleFile(t, s, "1a-repeat.md", "Repeat")
		e := idleEngine(t, s)
		for n := 0; n < 2; n++ {
			e.mu.Lock()
			r, err := e.snapshotInbox(time.Now().Add(time.Duration(n)*time.Minute), "manual")
			e.mu.Unlock()
			must(t, err)
			r.Finished = time.Now()
		}
		if _, err := os.Stat(filepath.Join(s.folder("inbox"), "1a-repeat.md")); err != nil {
			t.Fatalf("keep removed prompt: %v", err)
		}
	})

	t.Run("take fails", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		queued := queuedPrompt(4, "queued.md", "a", "upload", "", "Queued")
		withQueue(t, e, queued)
		save := writeQueue
		t.Cleanup(func() { writeQueue = save })
		writeQueue = func(*settings, *queueState) error { return errors.New("disk full") }
		e.mu.Lock()
		r, err := e.snapshotInbox(time.Now(), "manual")
		e.mu.Unlock()
		if err != nil || r == nil || e.queueFault == nil {
			t.Fatalf("committed run/take fault: run=%v err=%v fault=%v", r, err, e.queueFault)
		}
		r.Finished = time.Now()
		e.mu.Lock()
		_, err = e.snapshotInbox(time.Now().Add(time.Minute), "manual")
		e.mu.Unlock()
		if err == nil {
			t.Fatal("queue fault allowed a second start")
		}
	})

	t.Run("run now", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		e := idleEngine(t, s)
		answer := queueCall(t, e, "POST", "/api/runs", "{}")
		var issue struct {
			Code      string `json:"code"`
			Error     string `json:"error"`
			Retryable bool   `json:"retryable"`
		}
		must(t, json.Unmarshal(answer.Body.Bytes(), &issue))
		if answer.Code != http.StatusConflict || issue.Code != "nothing_scheduled" || issue.Error != "Nothing is scheduled. Add a prompt first." || issue.Retryable {
			t.Fatalf("answered %d %+v", answer.Code, issue)
		}
	})
}

func TestQueueSettings(t *testing.T) {
	if !defaults()["folders"]["schedule_by_name"].(bool) {
		t.Fatal("missing setting did not default true")
	}
	t.Setenv("NIGHTAGENT_FOLDERS_SCHEDULE_BY_NAME", "false")
	s := testSettings(t, nil)
	if s.flag("folders", "schedule_by_name") {
		t.Fatal("environment override was ignored")
	}
	for _, file := range []string{"nightagent.example.yaml", filepath.Join("docker", "nightagent.yaml")} {
		b, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(b), "schedule_by_name: false") {
			t.Fatalf("%s does not opt fresh installs out: %v", file, err)
		}
	}

	t.Run("live", func(t *testing.T) {
		must(t, os.Unsetenv("NIGHTAGENT_FOLDERS_SCHEDULE_BY_NAME"))
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		answer := queueCall(t, e, "PUT", "/api/settings", `{"folders":{"schedule_by_name":false}}`)
		if answer.Code != http.StatusOK || !strings.Contains(answer.Body.String(), `"restart_required":false`) || e.s.flag("folders", "schedule_by_name") {
			t.Fatalf("live save answered %d %s", answer.Code, answer.Body)
		}
	})
}

func TestQueueJoinHookLostSession(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	r := persistedGraphRun(t, e, s)
	join := r.Steps[2]
	make := makeJoinNote
	t.Cleanup(func() { makeJoinNote = make })
	makeJoinNote = func(*settings, string, []string, map[string]string) (string, error) { return "Parent answers", nil }
	// A retried join whose saved session the harness no longer has.
	input := attemptInput{session: "gone", parents: []string{r.Steps[0].Name, r.Steps[1].Name}, lanes: map[string]string{r.Steps[0].Name: "a", r.Steps[1].Name: "b"}, at: time.Now(), cancel: func(error) {}}
	o, _ := e.attempt(context.Background(), job{r.ID, join.Name}, s, input)
	if o.err != nil || o.session == "" || o.session == "gone" {
		t.Fatalf("the join did not start over: session %q, %v", o.session, o.err)
	}
	// The fake harness keeps the prompt of each new session in a file named after it.
	given, err := os.ReadFile(filepath.Join(os.Getenv("FAKE_CLAUDE_STATE"), o.session))
	must(t, err)
	if !strings.HasPrefix(string(given), "Parent answers\n\nJoin") {
		t.Fatalf("the new session of a join was given %q, without its parents' answers", given)
	}
}

func TestQueueJoinHook(t *testing.T) {
	s := quietSettings(t, func(c config) { c["report"]["url"] = "" })
	e := idleEngine(t, s)
	r := persistedGraphRun(t, e, s)
	join := r.Steps[2]
	called := make(chan attemptInput, 1)
	make := makeJoinNote
	t.Cleanup(func() { makeJoinNote = make })
	makeJoinNote = func(_ *settings, runID string, parents []string, lanes map[string]string) (string, error) {
		called <- attemptInput{parents: slices.Clone(parents), lanes: lanes}
		if runID != r.ID {
			t.Errorf("run id %q", runID)
		}
		return "Parent answers", nil
	}
	join.Attempts = 1
	input := attemptInput{parents: []string{r.Steps[0].Name, r.Steps[1].Name}, lanes: map[string]string{r.Steps[0].Name: "a", r.Steps[1].Name: "b"}, at: time.Now(), cancel: func(error) {}}
	_, _ = e.attempt(context.Background(), job{r.ID, join.Name}, s, input)
	select {
	case got := <-called:
		if !slices.Equal(got.parents, input.parents) || got.lanes[r.Steps[1].Name] != "b" {
			t.Fatalf("join input: %+v", got)
		}
	default:
		t.Fatal("join note hook was not called")
	}

	// The harness still has the saved session; TestQueueJoinHookLostSession is the one it lost.
	write(t, filepath.Join(os.Getenv("FAKE_CLAUDE_STATE"), "saved"), "Parent answers\n\nJoin")
	input.session = "saved"
	_, _ = e.attempt(context.Background(), job{r.ID, join.Name}, s, input)
	select {
	case <-called:
		t.Fatal("retry rebuilt the join note")
	default:
	}

	p := prompt{Body: "Body {branch}", Preamble: "Answer {branch}", Branch: "night/run/a", InRun: true}
	args, err := commandArgs(s, p, "")
	must(t, err)
	joined := strings.Join(args, "\n")
	if !strings.Contains(joined, "Answer {branch}\n\nBody night/run/a") {
		t.Fatalf("new-session preamble: %q", joined)
	}
	args, err = commandArgs(s, p, "saved")
	must(t, err)
	if strings.Contains(strings.Join(args, "\n"), "Answer {branch}") {
		t.Fatal("resume included the preamble")
	}
}
