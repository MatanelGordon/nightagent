package main

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

var everyDay = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

func statusNightly(t *testing.T, e *engine) map[string]any {
	t.Helper()
	nightly, ok := readStatus(t, e)["nightly"].(map[string]any)
	if !ok {
		t.Fatalf("status has no nightly object: %v", readStatus(t, e))
	}
	return nightly
}

// waitForTheNight puts one prompt into the queue of an engine that is due at 17:00 on a Friday.
func waitForTheNight(t *testing.T) (*engine, *settings) {
	t.Helper()
	s := nightlySettings(t)
	e := idleEngine(t, s)
	withQueue(t, e, queuedPrompt(91, "queued.md", "a", "upload", "", "Queued"))
	return e, s
}

func unfinishedRun(t *testing.T, e *engine, by string) string {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	r, err := e.createRun(time.Now(), []prompt{{Name: "active.md", Chain: "a", Raw: []byte("Active")}}, nil, nil, by)
	must(t, err)
	return r.ID
}

func TestStatusNightly(t *testing.T) {
	t.Run("no weekday", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		nightly := statusNightly(t, e)
		if nightly["ok"] != false || nightly["code"] != "no_days" || len(nightly) != 2 {
			t.Fatalf("nightly = %v", nightly)
		}
	})

	t.Run("a start will come", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, func(c config) { c["schedule"]["days"] = everyDay }))
		status := readStatus(t, e)
		if nightly := status["nightly"].(map[string]any); nightly["ok"] != true || len(nightly) != 1 || status["next"] == nil {
			t.Fatalf("nightly = %v, next = %v", nightly, status["next"])
		}
	})

	t.Run("fault", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, func(c config) { c["schedule"]["days"] = everyDay }))
		withQueue(t, e, queuedPrompt(92, "queued.md", "a", "upload", "", "Queued"))
		e.fault = errors.New("the disk is full")
		status := readStatus(t, e)
		nightly, start := status["nightly"].(map[string]any), status["start"].(map[string]any)
		if nightly["ok"] != false || nightly["code"] != "fault" || start["ok"] != false || start["code"] != "fault" || status["next"] != nil {
			t.Fatalf("nightly = %v, start = %v, next = %v", nightly, start, status["next"])
		}
	})

	t.Run("a night that waits for a moment is the next one", func(t *testing.T) {
		e, s := waitForTheNight(t)
		e.startToken = "a manual start collects"
		dispatchNight(e, friday(s, "17:00:01"))
		status := readStatus(t, e)
		next, err := time.Parse(time.RFC3339, status["next"].(string))
		if err != nil || !next.Equal(friday(s, "17:00:00")) || status["nightly"].(map[string]any)["ok"] != true {
			t.Fatalf("next = %v, nightly = %v (%v)", status["next"], status["nightly"], err)
		}
	})

	t.Run("behind", func(t *testing.T) {
		for by, want := range map[string]bool{"schedule": true, "manual": true, "immediate": false, "rerun": false} {
			e := idleEngine(t, quietSettings(t, nil))
			id := unfinishedRun(t, e, by)
			if behind := statusNightly(t, e)["behind"]; want && behind != id || !want && behind != nil {
				t.Errorf("an unfinished %s run %s gives behind = %v", by, id, behind)
			}
		}
	})
}

// TestStatusMissedNight: each way in which a nightly start is given up, and
// what is no miss. A run that takes the queue ends it.
func TestStatusMissedNight(t *testing.T) {
	wantMissed := func(t *testing.T, e *engine, s *settings, code string) {
		t.Helper()
		missed, _ := statusNightly(t, e)["missed"].(map[string]any)
		if code == "" {
			if missed != nil {
				t.Fatalf("missed = %v, want none", missed)
			}
			return
		}
		at, err := time.Parse(time.RFC3339, fieldText(missed["at"]))
		if missed["code"] != code || err != nil || !at.Equal(friday(s, "17:00:00")) {
			t.Fatalf("missed = %v (%v), want %s", missed, err, code)
		}
	}
	due := func(e *engine, s *settings) { dispatchNight(e, friday(s, "17:00:01")) }

	t.Run("another run", func(t *testing.T) {
		e, s := waitForTheNight(t)
		unfinishedRun(t, e, "manual")
		due(e, s)
		wantMissed(t, e, s, "run_active")
	})
	t.Run("an invalid prompt", func(t *testing.T) {
		s := nightlySettings(t)
		scheduleFile(t, s, "1a-empty.md", "")
		e := idleEngine(t, s)
		due(e, s)
		wantMissed(t, e, s, "invalid_prompt")
	})
	t.Run("another failure, until a run takes the queue", func(t *testing.T) {
		e, s := waitForTheNight(t)
		copied := filepath.Join(queueDir(s), e.queue.Entries[0].ID, "prompt.md")
		must(t, os.Rename(copied, copied+".away"))
		due(e, s)
		wantMissed(t, e, s, "failed")
		must(t, os.Rename(copied+".away", copied))
		unfinished := unfinishedRun(t, e, "immediate")
		wantMissed(t, e, s, "failed")
		e.runs[0].Finished = time.Now()
		if r := startQueuedNight(t, e); r.ID == unfinished {
			t.Fatal("the queue did not start")
		}
		wantMissed(t, e, s, "")
	})
	t.Run("not running", func(t *testing.T) {
		e, s := waitForTheNight(t)
		e.noteMissedNight(friday(s, "16:00:00"), friday(s, "18:00:00"))
		wantMissed(t, e, s, "not_running")
	})
	t.Run("stopped while the night waited", func(t *testing.T) {
		e, s := waitForTheNight(t)
		write(t, filepath.Join(s.folder("results"), waitingScheduleFile), friday(s, "17:00:00").Format(time.RFC3339))
		if !e.resumeNight(friday(s, "17:00:05"), friday(s, "18:00:00")) {
			t.Fatal("the night that waited was not found")
		}
		wantMissed(t, e, s, "not_running")
	})
	t.Run("nothing was scheduled", func(t *testing.T) {
		s := nightlySettings(t)
		e := idleEngine(t, s)
		due(e, s)
		wantMissed(t, e, s, "")
		e.noteMissedNight(friday(s, "16:00:00"), friday(s, "18:00:00"))
		wantMissed(t, e, s, "")
		unfinishedRun(t, e, "manual")
		e.nightly = ""
		must(t, os.Remove(filepath.Join(s.folder("results"), ".last-schedule")))
		due(e, s)
		wantMissed(t, e, s, "")
	})
}

// TestByNameRuns: the queue, the list of waiting files and the status count
// the same files as the start takes.
func TestByNameRuns(t *testing.T) {
	for name, test := range map[string]struct {
		byName bool
		files  map[string]string
		queued []queuedTestPrompt
		want   []string
	}{
		"by-name off":            {false, map[string]string{"1a-plan.md": "Plan"}, nil, nil},
		"a name that fits":       {true, map[string]string{"1a-plan.md": "Plan", "plan.md": "Draft"}, nil, []string{"1a-plan.md"}},
		"no name fits":           {true, map[string]string{"plan.md": "Draft", "notes.txt": "Notes"}, nil, nil},
		"a step twice stops all": {true, map[string]string{"1a-one.md": "One", "01a-two.md": "Two", "1b-other.md": "Other"}, nil, nil},
		"empty prompt stops all": {true, map[string]string{"1a-empty.md": "", "1b-valid.md": "Valid"}, nil, nil},
		"blank prompt stops all": {true, map[string]string{"1a-blank.md": " \t\n", "1b-valid.md": "Valid"}, nil, nil},
		"invalid replacement stops all": {true, map[string]string{"1a-plan.md": "   ", "1b-next.md": "Next"}, []queuedTestPrompt{
			queuedPrompt(1, "1a-plan.md", "a", "source", "1a-plan.md", "New"),
		}, nil},
		"same size, different text": {true, map[string]string{"1a-plan.md": "Old"}, []queuedTestPrompt{
			queuedPrompt(1, "1a-plan.md", "a", "source", "1a-plan.md", "New"),
		}, []string{"1a-plan.md"}},
		"a queued copy runs instead": {true, map[string]string{"1a-plan.md": "Plan", "1b-new.md": "Newer text"}, []queuedTestPrompt{
			queuedPrompt(1, "1a-plan.md", "a", "source", "1a-plan.md", "Plan"), queuedPrompt(2, "1b-new.md", "b", "source", "1b-new.md", "New"),
		}, []string{"1b-new.md"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = test.byName })
			prompts(t, s, test.files)
			e := idleEngine(t, s)
			withQueue(t, e, test.queued...)

			byName := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")["by_name"].(map[string]any)
			if byName["runs"] != float64(len(test.want)) || byName["source"] != "" {
				t.Errorf("by_name = %v, want runs %d", byName, len(test.want))
			}
			var runs []string
			waiting := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue/waiting", ""), http.StatusOK, "")
			for _, item := range waiting["items"].([]any) {
				if item := item.(map[string]any); item["runs"] == true {
					runs = append(runs, item["name"].(string))
				} else if item["runs"] != false {
					t.Errorf("%v has no runs", item["name"])
				}
			}
			wantNames(t, "the waiting list", runs, test.want)
			if start := statusStart(t, e); start["ok"] != (len(test.want)+len(test.queued) > 0) {
				t.Errorf("start = %v", start)
			}

			e.mu.Lock()
			r, err := e.snapshotInbox(time.Now(), "manual")
			e.mu.Unlock()
			var taken []string
			if err == nil {
				for _, p := range r.Steps {
					if p.Entry == "" {
						taken = append(taken, p.sourceFile())
					}
				}
			}
			wantNames(t, "the start", taken, test.want)
		})
	}

	t.Run("the inbox is off", func(t *testing.T) {
		e := sourcesAPIEngine(t, "folders:\n  schedule_by_name: true\nsources:\n  - id: default\n    enabled: false\n")
		scheduleFile(t, e.s, "1a-plan.md", "Plan")
		byName := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")["by_name"].(map[string]any)
		if byName["runs"] != float64(0) || byName["waiting"] != float64(1) || statusStart(t, e)["ok"] != false {
			t.Fatalf("by_name = %v, start = %v", byName, statusStart(t, e))
		}
	})

	t.Run("a held file keeps its chain waiting", func(t *testing.T) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-held.md": "Held", "2a-next.md": "Next", "1b-free.md": "Free"})
		e := idleEngine(t, s)
		inbox, _ := e.sourceNamed("")
		inbox.(*folderSource).setHeld([]folderTaken{{Name: "1a-held.md"}}, nil)
		byName := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")["by_name"].(map[string]any)
		if byName["runs"] != float64(1) {
			t.Fatalf("by_name = %v", byName)
		}
	})
}

func wantNames(t *testing.T, who string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s takes %q, want %q", who, got, want)
	}
}
