package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type blockedRunResponse struct {
	header        http.Header
	status        int
	body          bytes.Buffer
	headerWritten chan struct{}
	continueWrite chan struct{}
	bodyWritten   chan struct{}
}

func newBlockedRunResponse() *blockedRunResponse {
	return &blockedRunResponse{
		header:        http.Header{},
		headerWritten: make(chan struct{}),
		continueWrite: make(chan struct{}),
		bodyWritten:   make(chan struct{}),
	}
}

func (w *blockedRunResponse) Header() http.Header { return w.header }

func (w *blockedRunResponse) WriteHeader(status int) {
	w.status = status
	close(w.headerWritten)
	<-w.continueWrite
}

func (w *blockedRunResponse) Write(body []byte) (int, error) {
	n, err := w.body.Write(body)
	close(w.bodyWritten)
	return n, err
}

func assertPostRunsSnapshotsResponse(t *testing.T, e *engine, body string) {
	t.Helper()
	response := newBlockedRunResponse()
	request := httptest.NewRequest(http.MethodPost, "/api/runs", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	returned := make(chan struct{})
	go func() {
		e.postRuns(response, request)
		close(returned)
	}()
	<-response.headerWritten

	e.mu.Lock()
	r := e.runs[0]
	e.mu.Unlock()
	mutated, stop, mutationDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(mutationDone)
		first := true
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			r.Steps[0].Status = []string{"queued", "running"}[i%2]
			if first {
				close(mutated)
				first = false
			}
		}
	}()
	<-mutated
	close(response.continueWrite)
	<-response.bodyWritten
	close(stop)
	<-mutationDone
	<-returned

	if response.status != http.StatusCreated {
		t.Fatalf("start answered %d: %s", response.status, response.body.String())
	}
	var answer map[string]any
	must(t, json.Unmarshal(response.body.Bytes(), &answer))
	if answer["id"] != r.ID {
		t.Fatalf("start answered with run %v, want %s", answer["id"], r.ID)
	}
}

func TestPostRunsSnapshotsResponseBeforeWrite(t *testing.T) {
	t.Run("inbox", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		withQueue(t, e, queuedPrompt(84, "queued.md", "a", "upload", "", "Queued"))
		assertPostRunsSnapshotsResponse(t, e, `{}`)
	})
	t.Run("history", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(s, "1a-again.md", "Again"))
		assertPostRunsSnapshotsResponse(t, e, historyBody(oldID, "1a-again.md"))
	})
}

func TestRunImmediatelyWaitsForSlot(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	oldID := finishedHistoryRun(t, e, time.Now().Add(-2*time.Hour), "manual", historyInboxPrompt(s, "1a-again.md", "Again"))
	e.mu.Lock()
	active, err := e.createRun(time.Now().Add(-time.Minute), []prompt{{Name: "active.md", Chain: "a", Raw: []byte("Active")}}, nil, nil, "manual")
	must(t, err)
	active.Paused = true
	must(t, e.persist(active))
	e.mu.Unlock()

	status, answer := postRuns(t, e, historyBody(oldID, "1a-again.md"))
	if status != http.StatusCreated || answer["behind"] != active.ID {
		t.Fatalf("waiting start answered %d: %v", status, answer)
	}
	e.mu.Lock()
	waiting := e.getRun(fmt.Sprint(answer["id"]))
	if e.slotOwner() != active || waiting.Steps[0].Status != "queued" {
		t.Fatalf("slot owner %v, waiting %+v", e.slotOwner(), waiting)
	}
	e.dispatch(time.Now())
	if waiting.Steps[0].Status != "queued" {
		t.Fatalf("waiting step launched as %s", waiting.Steps[0].Status)
	}
	active.Steps[0].Status, active.Finished = "done", time.Now()
	must(t, e.persist(active))
	e.dispatch(time.Now())
	started := waiting.Steps[0].Status != "queued"
	e.mu.Unlock()
	if !started {
		t.Fatal("waiting rerun did not start when the older run finished")
	}
	e.tasks.Wait()
}

func TestRunImmediatelyRecoversWaitingRun(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	oldID := finishedHistoryRun(t, e, time.Now().Add(-2*time.Hour), "manual", historyInboxPrompt(s, "1a-again.md", "Again"))
	e.mu.Lock()
	active, err := e.createRun(time.Now().Add(-time.Minute), []prompt{{Name: "active.md", Chain: "a", Raw: []byte("Active")}}, nil, nil, "manual")
	must(t, err)
	active.Paused = true
	must(t, e.persist(active))
	e.mu.Unlock()
	status, answer := postRuns(t, e, historyBody(oldID, "1a-again.md"))
	if status != http.StatusCreated || answer["behind"] != active.ID {
		t.Fatalf("waiting start answered %d: %v", status, answer)
	}
	waitingID := fmt.Sprint(answer["id"])
	e.close()

	again, err := newEngine(s)
	must(t, err)
	t.Cleanup(again.close)
	again.mu.Lock()
	recoveredActive, recoveredWaiting := again.getRun(active.ID), again.getRun(waitingID)
	if recoveredActive == nil || recoveredWaiting == nil || again.slotOwner() != recoveredActive || recoveredWaiting.Steps[0].Status != "queued" || recoveredWaiting.Trigger != "rerun" {
		again.mu.Unlock()
		t.Fatalf("recovered active %+v, waiting %+v, owner %+v", recoveredActive, recoveredWaiting, again.slotOwner())
	}
	recoveredActive.Steps[0].Status, recoveredActive.Finished = "done", time.Now()
	must(t, again.persist(recoveredActive))
	again.dispatch(time.Now())
	started := recoveredWaiting.Steps[0].Status != "queued"
	again.mu.Unlock()
	if !started {
		t.Fatal("recovered waiting rerun did not start")
	}
	again.tasks.Wait()
}

func TestRunImmediatelyOrdersOtherTriggers(t *testing.T) {
	t.Run("behind nightly", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		oldID := finishedHistoryRun(t, e, time.Now().Add(-2*time.Hour), "manual", historyInboxPrompt(s, "1a-again.md", "Again"))
		scheduleFile(t, s, "1a-night.md", "Night")
		e.mu.Lock()
		nightly, err := e.trigger("schedule", time.Now())
		e.mu.Unlock()
		must(t, err)
		status, answer := postRuns(t, e, historyBody(oldID, "1a-again.md"))
		if status != http.StatusCreated || answer["behind"] != nightly.ID || e.slotOwner() != nightly {
			t.Fatalf("nightly first: %d %v, owner %+v", status, answer, e.slotOwner())
		}
	})

	t.Run("the chain waits for a rerun", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		oldID := finishedHistoryRun(t, e, time.Now().Add(-2*time.Hour), "manual", historyInboxPrompt(s, "1a-again.md", "Again"))
		status, answer := postRuns(t, e, historyBody(oldID, "1a-again.md"))
		if status != http.StatusCreated {
			t.Fatalf("rerun answered %d: %v", status, answer)
		}
		rerun := e.getRun(fmt.Sprint(answer["id"]))
		rerun.Paused = true
		scheduleFile(t, s, "1a-night.md", "Night")
		e.mu.Lock()
		_, err := e.trigger("schedule", time.Now())
		e.mu.Unlock()
		var refused *startError
		if !errors.As(err, &refused) || refused.Reason != "run_active" || e.slotOwner() != rerun || len(e.runs) != 2 {
			t.Fatalf("a start of the chain beside the rerun: %v, runs %d, owner %+v", err, len(e.runs), e.slotOwner())
		}
	})

	t.Run("due recurring waits", func(t *testing.T) {
		m := manual(t, recurringSettings(t, nil))
		oldID := finishedHistoryRun(t, m.e, time.Now().Add(-2*time.Hour), "manual", historyInboxPrompt(m.e.s, "1a-again.md", "Again"))
		status, answer := postRuns(t, m.e, historyBody(oldID, "1a-again.md"))
		if status != http.StatusCreated {
			t.Fatalf("rerun answered %d: %v", status, answer)
		}
		rerun := m.e.getRun(fmt.Sprint(answer["id"]))
		rerun.Paused = true
		m.add("review", quarterHourly, "Review")
		m.settle(instant(t, "2026-12-21T08:50:00Z"))
		due := instant(t, "2026-12-21T09:00:00Z")
		m.tick(due)
		if recurringRuns(m.e) != 0 || m.e.slotOwner() != rerun {
			t.Fatalf("due recurring overtook rerun: runs %d, owner %+v", recurringRuns(m.e), m.e.slotOwner())
		}
		m.finishRun(rerun, "done", due)
		m.tick(due.Add(time.Second))
		if recurringRuns(m.e) != 1 {
			t.Fatalf("due recurring runs = %d", recurringRuns(m.e))
		}
	})
}

func recurringRuns(e *engine) int {
	count := 0
	for _, r := range e.runs {
		if r.Origin != nil {
			count++
		}
	}
	return count
}

func TestRunImmediatelyConcurrentClicks(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(s, "1a-again.md", "Again"))
	start := make(chan struct{})
	type result struct {
		status int
		answer map[string]any
		err    error
	}
	results := make(chan result, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for range 2 {
		go func() {
			ready.Done()
			<-start
			response := send(e, http.MethodPost, "/api/runs", historyBody(oldID, "1a-again.md"), nil)
			answer := map[string]any{}
			err := json.Unmarshal(response.Body.Bytes(), &answer)
			results <- result{response.Code, answer, err}
		}()
	}
	ready.Wait()
	close(start)
	got := []result{<-results, <-results}
	ids, behind := []string{}, []string{}
	for _, item := range got {
		if item.err != nil || item.status != http.StatusCreated {
			t.Fatalf("concurrent start answered %d: %v (%v)", item.status, item.answer, item.err)
		}
		ids = append(ids, fmt.Sprint(item.answer["id"]))
		if item.answer["behind"] != nil {
			behind = append(behind, fmt.Sprint(item.answer["behind"]))
		}
	}
	if ids[0] == ids[1] || len(behind) != 1 || !slices.Contains(ids, behind[0]) {
		t.Fatalf("concurrent ids %v, behind %v", ids, behind)
	}
}

func TestRunImmediatelyFaultAndShutdown(t *testing.T) {
	t.Run("fault", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(s, "1a-again.md", "Again"))
		e.mu.Lock()
		e.fault = errors.New("private storage detail")
		e.mu.Unlock()
		status, answer := postRuns(t, e, historyBody(oldID, "1a-again.md"))
		if status != http.StatusInternalServerError || answer["code"] != "start_failed" || strings.Contains(fmt.Sprint(answer), "private storage detail") {
			t.Fatalf("fault answered %d: %v", status, answer)
		}
	})

	t.Run("shutdown", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(s, "1a-again.md", "Again"))
		e.shutdown("finished", nil)
		status, answer := postRuns(t, e, historyBody(oldID, "1a-again.md"))
		if status != http.StatusInternalServerError || answer["code"] != "start_failed" || len(e.runs) != 1 {
			t.Fatalf("shutdown answered %d: %v, runs %d", status, answer, len(e.runs))
		}
	})
}

func TestRunImmediatelyEvents(t *testing.T) {
	got := captureEvents(t)
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", historyInboxPrompt(s, "1a-again.md", "Again"))
	status, answer := postRuns(t, e, historyBody(oldID, "1a-again.md"))
	if status != http.StatusCreated {
		t.Fatalf("rerun answered %d: %v", status, answer)
	}
	started := runRecord(t, got, "run.started", fmt.Sprint(answer["id"]))
	if !is(started, "trigger", "rerun") || !is(started, "rerun_of", []string{oldID + "/1a-again.md"}) {
		t.Fatalf("started record = %+v", started)
	}
	status, _ = postRuns(t, e, historyBody("missing", "1a-again.md"))
	if status != http.StatusNotFound {
		t.Fatalf("missing history answered %d", status)
	}
	refused := got.named("run.not_started")
	if len(refused) != 1 || !is(refused[0], "trigger", "rerun") {
		t.Fatalf("not started records = %+v", refused)
	}
}

func TestRunImmediatelyPublishesToSource(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src := publishMemory("team")
	e := withSources(t, s, src)
	oldID := finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", prompt{Name: "team.1a-work.md", Chain: "team.a", Raw: []byte("Work"), Source: "team", File: "1a-work.md"})
	status, answer := postRuns(t, e, historyBody(oldID, "team.1a-work.md"))
	if status != http.StatusCreated {
		t.Fatalf("rerun answered %d: %v", status, answer)
	}
	e.mu.Lock()
	r := e.getRun(fmt.Sprint(answer["id"]))
	p := r.Steps[0]
	p.Status, p.Finished, r.Finished = "done", time.Now(), time.Now()
	e.queuePublish(p)
	must(t, e.persist(r))
	write(t, filepath.Join(s.folder("results"), r.ID, outputName(p.Name, ".md")), "answer")
	e.dispatchPublish(time.Now())
	e.mu.Unlock()
	e.tasks.Wait()
	src.mu.Lock()
	published := append([]outputSet(nil), src.published...)
	src.mu.Unlock()
	if len(published) != 1 || published[0].Run != r.ID || published[0].Step != p.Name || p.Publish == nil || p.Publish.State != "done" {
		t.Fatalf("published = %+v, state %+v", published, p.Publish)
	}
}
