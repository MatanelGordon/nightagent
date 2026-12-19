package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 6. Reports and the model

// modelServer is a model server in the test's transport: answer gives the
// status and body for a path.
func modelServer(s *settings, answer func(path string) (int, any)) *reportModel {
	m := newReportModel(s)
	m.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		io.Copy(io.Discard, req.Body)
		status, body := answer(req.URL.Path)
		response := httptest.NewRecorder()
		response.Header().Set("Content-Type", "application/json")
		response.WriteHeader(status)
		json.NewEncoder(response).Encode(body)
		return response.Result(), nil
	})
	return m
}

// reportedNight runs one step and waits for its report. model makes the
// model of each report.
func reportedNight(t *testing.T, model func(*settings) *reportModel) (*engine, *settings, string) {
	t.Helper()
	s := testSettings(t, nil)
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	e := engineFor(t, s)
	t.Cleanup(e.close)
	if model != nil {
		e.mu.Lock()
		e.model = model
		e.mu.Unlock()
	}
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { return ended(r) && r.Steps[0].Report == "ready" })
	return e, s, id
}

// reportAgain changes the step, asks for a new report and waits for it.
func reportAgain(t *testing.T, got *capturedEvents, e *engine, id string, change func(p *step)) {
	t.Helper()
	// The record of the night's own report can follow its state by a moment, and
	// would then be taken for the new one: count from after it.
	for deadline := time.Now().Add(10 * time.Second); len(got.named("report.ready")) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the night's report was never recorded")
		}
	}
	before := len(got.named("report.ready"))
	locked(e, id, func(r *run) {
		change(r.Steps[0])
		must(t, e.control(r, r.Steps[0], "report"))
	})
	for deadline := time.Now().Add(10 * time.Second); len(got.named("report.ready")) == before; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no new report")
		}
	}
}

// incomplete causes report.incomplete by a change before a new report.
func incomplete(missing string, change func(t *testing.T, s *settings, id string, p *step)) func(t *testing.T, got *capturedEvents) {
	return func(t *testing.T, got *capturedEvents) {
		e, s, id := reportedNight(t, nil)
		if missing == "summary" {
			e.mu.Lock()
			e.model = func(s *settings) *reportModel { return fakeModel(s, true) }
			e.mu.Unlock()
		}
		reportAgain(t, got, e, id, func(p *step) { change(t, s, id, p) })
		got.waitFor("report.incomplete", 5*time.Second) // written just after report.ready
		found := got.named("report.incomplete")
		if len(found) != 1 || !is(found[0], "missing", []string{missing}) || found[0].Step != "1a-work.md" {
			t.Fatalf("incomplete: %+v", found)
		}
	}
}

func stateFile(s *settings, id, name string) string {
	return filepath.Join(s.folder("results"), id, ".state", name)
}

var _ = addEventCases(
	eventCase{event: "report.ready", variant: "counted by the server", cause: func(t *testing.T, got *capturedEvents) {
		withUsage := func(s *settings) *reportModel {
			return modelServer(s, func(path string) (int, any) {
				if path == "/tokenize" {
					return 404, map[string]string{"detail": "Not Found"}
				}
				return 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": testSummary}}}, "usage": map[string]int{"prompt_tokens": 120, "completion_tokens": 30}}
			})
		}
		reportedNight(t, withUsage)
		ready := oneAbout(t, got, "report.ready", "1a-work.md")
		if !is(ready, "prompt_tokens", 120) || !is(ready, "completion_tokens", 30) || !is(ready, "estimated_tokens", true) || !is(ready, "model", "test-model") || !is(ready, "calls", 1) || ready.Data["duration_s"] == nil {
			t.Fatalf("ready: %+v", ready)
		}
	}},
	eventCase{event: "report.ready", variant: "not counted", cause: func(t *testing.T, got *capturedEvents) {
		reportedNight(t, nil)
		ready := oneAbout(t, got, "report.ready", "1a-work.md")
		if !lacks(ready, "prompt_tokens", "completion_tokens") || !is(ready, "estimated_tokens", false) {
			t.Fatalf("ready: %+v", ready)
		}
	}},
	eventCase{event: "report.failed", cause: func(t *testing.T, got *capturedEvents) {
		s := testSettings(t, nil)
		prompts(t, s, map[string]string{"1a-work.md": "Work"})
		e := engineFor(t, s)
		t.Cleanup(e.close)
		e.mu.Lock()
		e.model = func(s *settings) *reportModel {
			return modelServer(s, func(string) (int, any) { return 500, map[string]string{"message": "KV cache full"} })
		}
		e.mu.Unlock()
		startTest(t, e)
		for deadline := time.Now().Add(10 * time.Second); len(got.named("report.failed")) < 3; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("not three failures")
			}
		}
		e.close()
		failed := got.named("report.failed")
		if !is(failed[0], "status", 500) || !strings.Contains(fieldText(failed[0].Data["err"]), "KV cache full") || failed[0].Data["retry_at"] == nil || failed[0].Step != "1a-work.md" {
			t.Fatalf("failed: %+v", failed[0])
		}
		wantFolds(t, failed)
	}},
	eventCase{event: "report.incomplete", variant: "answer", cause: incomplete("answer", func(t *testing.T, s *settings, id string, p *step) {
		must(t, os.Remove(filepath.Join(s.folder("results"), id, "1a-work.md")))
	})},
	eventCase{event: "report.incomplete", variant: "session", cause: incomplete("session", func(t *testing.T, s *settings, id string, p *step) {
		log := stateFile(s, id, "1a-work.md.log")
		must(t, os.Remove(log))
		must(t, os.MkdirAll(log, 0750))
		write(t, filepath.Join(log, "keep"), "a folder in place of the step log")
	})},
	eventCase{event: "report.incomplete", variant: "session_cut", cause: incomplete("session_cut", func(t *testing.T, s *settings, id string, p *step) {
		p.Output = &outputState{State: "cut", At: time.Now(), LimitMB: 200}
	})},
	eventCase{event: "report.incomplete", variant: "session_removed", cause: incomplete("session_removed", func(t *testing.T, s *settings, id string, p *step) {
		must(t, os.Remove(stateFile(s, id, "1a-work.md.log")))
		must(t, os.Remove(stateFile(s, id, "1a-work.md.times")))
		p.Output = &outputState{State: "removed", At: time.Now(), KeepDays: 7}
	})},
	eventCase{event: "report.incomplete", variant: "summary", cause: incomplete("summary", func(t *testing.T, s *settings, id string, p *step) {})},
	eventCase{event: "report.requeued", cause: func(t *testing.T, got *capturedEvents) {
		e, _, id := reportedNight(t, nil)
		reportAgain(t, got, e, id, func(p *step) {})
		oneAbout(t, got, "report.requeued", "1a-work.md")
	}},
	eventCase{event: "model.called", variant: "report", cause: func(t *testing.T, got *capturedEvents) {
		reportedNight(t, nil)
		called := map[string]bool{}
		for _, r := range got.named("model.called") {
			called[fmt.Sprint(r.Data["purpose"], " ", r.Data["endpoint"], " ", r.Data["status"])] = r.Step == "1a-work.md"
		}
		if !called["report /v1/chat/completions 200"] || !called["report /tokenize 200"] {
			t.Fatalf("called: %v", called)
		}
	}},
	eventCase{event: "model.called", variant: "test", cause: func(t *testing.T, got *capturedEvents) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			respond(w, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "NIGHTAGENT_OK"}}}, "usage": map[string]int{"prompt_tokens": 9, "completion_tokens": 3}})
		}))
		defer server.Close()
		s := testSettings(t, func(c config) { c["report"]["url"] = server.URL })
		_, err := testModel(context.Background(), s)
		must(t, err)
		called := got.named("model.called")
		if len(called) != 1 || !is(called[0], "purpose", "test") || !is(called[0], "status", 200) || !is(called[0], "prompt_tokens", 9) || !is(called[0], "completion_tokens", 3) {
			t.Fatalf("called: %+v", called)
		}
	}},
	eventCase{event: "model.called", variant: "refused", cause: func(t *testing.T, got *capturedEvents) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		must(t, err)
		address := listener.Addr().String()
		listener.Close()
		s := testSettings(t, func(c config) { c["report"]["url"] = "http://" + address })
		if _, err := testModel(context.Background(), s); err == nil {
			t.Fatal("a closed port answered")
		}
		called := got.named("model.called")
		if len(called) != 1 || !is(called[0], "purpose", "test") || !lacks(called[0], "status", "prompt_tokens") {
			t.Fatalf("called: %+v", called)
		}
	}},
)
