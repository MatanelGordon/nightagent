package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestNightRunsAfterFailure runs the default for real with the fake harness:
// the step behind a failed step starts, its session is told which step failed
// and why, and every call for its report is told too.
func TestNightRunsAfterFailure(t *testing.T) {
	s := testSettings(t, nil)
	prompts(t, s, map[string]string{"1a-fail.md": "[FAIL] Simulate ordinary failure", "2a-next.md": "Then continue"})
	if _, err := os.Stat(s.list("harness", "command")[0]); err != nil {
		t.Fatal("build the fake with make test")
	}
	e := engineFor(t, s)
	defer e.close()
	var mu sync.Mutex
	var asked []string
	e.mu.Lock()
	e.model = func(s *settings) *reportModel {
		m := fakeModel(s, false)
		inner := m.client.Transport
		m.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			if req.URL.Path == "/v1/chat/completions" {
				mu.Lock()
				asked = append(asked, string(body))
				mu.Unlock()
			}
			req.Body = io.NopCloser(bytes.NewReader(body))
			return inner.RoundTrip(req)
		})
		return m
	}
	e.mu.Unlock()
	id := startTest(t, e)
	r := finish(t, e, id, func(r *run) bool {
		return !r.Finished.IsZero() && r.getStep("2a-next.md").Report == "ready"
	})
	fail, next := r.getStep("1a-fail.md"), r.getStep("2a-next.md")
	if fail.Status != "failed" || next.Status != "done" || next.Attempts != 1 || next.Started.Before(fail.Finished) {
		t.Fatalf("the step behind the failed step did not run after it: %+v, %+v", fail, next)
	}
	if len(next.FailedParents) != 1 || next.FailedParents[0].Step != "1a-fail.md" || next.FailedParents[0].Run != "" || next.FailedParents[0].Status != "failed" || next.FailedParents[0].Why == "" || fail.FailedParents != nil {
		t.Fatalf("failed parents saved with the steps: %+v, %+v", next.FailedParents, fail.FailedParents)
	}
	line := "1a-fail failed: " + next.FailedParents[0].Why
	got, err := os.ReadFile(filepath.Join(os.Getenv("FAKE_CLAUDE_STATE"), next.Session))
	must(t, err)
	if !strings.Contains(string(got), "Note from NightAgent: a step before this one failed, and this step runs anyway.\n- "+line+"\n") {
		t.Fatalf("the harness got no note about the failed step %q:\n%s", line, got)
	}
	mu.Lock()
	defer mu.Unlock()
	told := 0
	for _, question := range asked {
		if strings.Contains(question, "Previous step: 1a-fail failed: ") {
			told++
		}
	}
	if told == 0 {
		t.Fatalf("no call for a report was told that 1a-fail failed: %q", asked)
	}
}

// TestFailedParentFacts: the report is told what was saved when the step
// started, whatever the steps before it are now, in every call.
func TestFailedParentFacts(t *testing.T) {
	saved := savedParents("run-1", []parentEnd{{stepRef{"run-1", "1a-first.md"}, "failed", "exit status 1"}, {stepRef{"run-0", "other.md"}, "failed", ""}})
	if len(saved) != 2 || saved[0] != (failedParent{Step: "1a-first.md", Status: "failed", Why: "exit status 1"}) || saved[1] != (failedParent{Run: "run-0", Step: "other.md", Status: "failed"}) {
		t.Fatalf("saved: %+v", saved)
	}
	if got := failedParentFacts(step{Name: "2a-next.md"}); got != "" {
		t.Fatalf("facts of a step behind no failed step: %q", got)
	}
	facts := failedParentFacts(step{Name: "2a-next.md", FailedParents: saved})
	if facts != "Previous step: 1a-first failed: exit status 1\nPrevious step: other failed\n\n" {
		t.Fatalf("facts: %q", facts)
	}
	s := testSettings(t, nil)
	m := fakeModel(s, false)
	inner, calls := m.client.Transport, 0
	m.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if req.URL.Path == "/v1/chat/completions" {
			calls++
			if !strings.Contains(string(body), "Previous step: 1a-first failed: exit status 1") {
				t.Errorf("a call for the report lacks the failed step: %s", body)
			}
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		return inner.RoundTrip(req)
	})
	if _, err := m.summarizeStep(t.Context(), step{Name: "2a-next.md", Status: "done", FailedParents: saved}, "Work is done."); err != nil || calls == 0 {
		t.Fatalf("summary after %d calls: %v", calls, err)
	}
}
