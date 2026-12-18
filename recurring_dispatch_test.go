package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"
)

// manualScheduler runs the engine step by step with an explicit clock. Its
// background loops never start.
type manualScheduler struct {
	*recurring
	t *testing.T
}

func recurringSettings(t *testing.T, extra func(config)) *settings {
	return testSettings(t, func(c config) {
		c["recurring"]["enabled"] = true
		c["recurring"]["scripts_enabled"] = true
		c["recurring"]["scan_interval"] = "1s"
		c["schedule"]["timezone"] = "UTC"
		c["report"]["url"] = ""
		if extra != nil {
			extra(c)
		}
	})
}

func manual(t *testing.T, s *settings) *manualScheduler {
	t.Helper()
	e, err := newEngine(s)
	must(t, err)
	r, err := newRecurring(e, s.folder("scheduled"))
	must(t, err)
	e.recurring = r
	m := &manualScheduler{r, t}
	t.Cleanup(m.stop)
	return m
}

// stop releases the folder lock, as the end of the process would.
func (m *manualScheduler) stop() {
	m.e.tasks.Wait()
	m.e.lock.Close()
}

func (m *manualScheduler) add(id, rule, prompt string) {
	m.t.Helper()
	writeSchedule(m.t, m.root, id, filesFor(settingsJSON(id, true, rule), prompt))
}

// settle scans until edits count, then finishes every calculation.
func (m *manualScheduler) settle(now time.Time) {
	m.scan(now)
	m.scan(now.Add(settleDelay))
	m.calculateAll()
}

func (m *manualScheduler) calculateAll() {
	m.e.mu.Lock()
	m.startCalculations()
	m.e.mu.Unlock()
	m.e.tasks.Wait()
}

// tick dispatches once. New runs are paused so they hold the slot without
// starting Claude.
func (m *manualScheduler) tick(now time.Time) {
	m.e.mu.Lock()
	known := len(m.e.runs)
	m.e.dispatch(now)
	for _, r := range m.e.runs[:len(m.e.runs)-known] {
		r.Paused = true
	}
	m.e.mu.Unlock()
	m.calculateAll()
}

func (m *manualScheduler) finishRun(r *run, status string, now time.Time) {
	m.e.mu.Lock()
	defer m.e.mu.Unlock()
	for _, p := range r.Steps {
		transition(p, status, "", now)
	}
	r.Finished = now
	must(m.t, m.e.persist(r))
}

func (m *manualScheduler) wantNext(id, want string) {
	m.t.Helper()
	got := ""
	if next := m.items[id].record.Next; !next.IsZero() {
		got = next.Format(time.RFC3339)
	}
	if got != want {
		m.t.Fatalf("%s is next due at %q, want %q", id, got, want)
	}
}

func (m *manualScheduler) wantRuns(occurrences ...string) {
	m.t.Helper()
	var got []string
	for i := len(m.e.runs) - 1; i >= 0; i-- {
		if source := m.e.runs[i].Origin; source != nil {
			got = append(got, source.OccurrenceID)
		} else {
			got = append(got, "inbox")
		}
	}
	if strings.Join(got, " ") != strings.Join(occurrences, " ") {
		m.t.Fatalf("runs: %v, want %v", got, occurrences)
	}
}

func (m *manualScheduler) wantState(id, want string, now time.Time) {
	m.t.Helper()
	m.e.mu.Lock()
	defer m.e.mu.Unlock()
	if got, issue := m.state(m.items[id], now); got != want {
		m.t.Fatalf("%s is %s (%v), want %s", id, got, issue, want)
	}
}

const quarterHourly = `{"type":"cron","expression":"*/15 * * * *"}`

func TestRecurringDispatchRunsArchivedCopy(t *testing.T) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	body := "---\nmodel: special\nskip_report: true\n---\nOriginal text\r\n"
	m.add("review", quarterHourly, body)
	start := instant(t, "2026-12-21T08:50:00Z")
	m.settle(start)
	m.wantNext("review", "2026-12-21T09:00:00Z")
	m.tick(instant(t, "2026-12-21T08:59:59Z"))
	m.wantRuns()
	due := instant(t, "2026-12-21T09:00:00Z")
	m.tick(due)
	m.wantRuns("review@2026-12-21T09:00:00Z")
	m.wantNext("review", "2026-12-21T09:15:00Z")

	r := m.e.runs[0]
	if r.ID != "2026-12-21_0900" || r.Steps[0].Slug != "review" || r.Steps[0].Options.Model != "special" || r.Origin.Revision != m.items["review"].definition.Revision {
		t.Fatalf("run: %+v", r)
	}
	// Edits after admission must not reach the run.
	write(t, filepath.Join(m.root, "review", schedulePromptFile), "Edited")
	archived, err := os.ReadFile(filepath.Join(s.folder("archive"), r.ID, schedulePromptFile))
	must(t, err)
	if string(archived) != body {
		t.Fatalf("archived %q", archived)
	}
	for _, name := range []string{schedulePromptFile, scheduleSettingsFile} {
		if _, err = os.Stat(filepath.Join(m.root, "review", name)); err != nil {
			t.Fatalf("a run removed its source: %v", err)
		}
	}
	if _, err = os.Stat(filepath.Join(s.folder("results"), r.ID, ".state", scheduleSettingsFile)); err != nil {
		t.Fatalf("no audit copy: %v", err)
	}
	m.finishRun(r, "done", due)
	m.settle(due.Add(time.Minute))
	m.wantNext("review", "2026-12-21T09:15:00Z")
	m.tick(due.Add(15 * time.Minute))
	archived, err = os.ReadFile(filepath.Join(s.folder("archive"), m.e.runs[0].ID, schedulePromptFile))
	must(t, err)
	if string(archived) != "Edited" || len(m.e.runs) != 2 {
		t.Fatalf("the next run used %q", archived)
	}
}

// Dates missed while the service was down combine into one run.
func TestRecurringDispatchMissedTimes(t *testing.T) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("build", quarterHourly, "Work")
	started := instant(t, "2026-12-21T08:45:00Z")
	m.settle(started.Add(-5 * time.Minute))
	m.tick(started)
	m.finishRun(m.e.runs[0], "done", started.Add(5*time.Minute))
	m.wantNext("build", "2026-12-21T09:00:00Z")
	m.stop()

	m = manual(t, s)
	restart := instant(t, "2026-12-21T09:42:00Z")
	m.scan(restart)
	m.calculateAll()
	m.wantState("build", "waiting", restart)
	m.tick(restart)
	m.tick(restart.Add(time.Second))
	m.wantRuns("build@2026-12-21T08:45:00Z", "build@2026-12-21T09:00:00Z")
	m.wantNext("build", "2026-12-21T09:45:00Z")
}

// A schedule never queues behind its own run. Dates that arrive while it is still
// working are skipped, however that run ends.
func TestRecurringDispatchSkipsOverlap(t *testing.T) {
	started := instant(t, "2026-12-21T08:45:00Z")
	begin := func(t *testing.T, s *settings) *manualScheduler {
		m := manual(t, s)
		m.add("build", quarterHourly, "Work")
		m.settle(started.Add(-5 * time.Minute))
		m.tick(started)
		m.wantNext("build", "2026-12-21T09:00:00Z")
		return m
	}
	for _, status := range []string{"done", "failed", "canceled"} {
		t.Run(status, func(t *testing.T) {
			m := begin(t, recurringSettings(t, nil))
			m.tick(started.Add(15 * time.Minute))
			m.wantNext("build", "2026-12-21T09:15:00Z")
			m.tick(started.Add(47 * time.Minute)) // 09:32, past two more dates.
			m.wantNext("build", "2026-12-21T09:45:00Z")
			m.finishRun(m.e.runs[0], status, started.Add(50*time.Minute))
			m.tick(started.Add(50 * time.Minute))
			m.wantRuns("build@2026-12-21T08:45:00Z")
			m.tick(started.Add(time.Hour))
			m.wantRuns("build@2026-12-21T08:45:00Z", "build@2026-12-21T09:45:00Z")
		})
	}
	t.Run("retry of an older run", func(t *testing.T) {
		m := begin(t, recurringSettings(t, nil))
		m.finishRun(m.e.runs[0], "failed", started.Add(time.Minute))
		must(t, m.e.control(m.e.runs[0], m.e.runs[0].Steps[0], "retry"))
		m.e.runs[0].Paused = true
		m.tick(started.Add(15 * time.Minute))
		m.wantRuns("build@2026-12-21T08:45:00Z")
		m.wantNext("build", "2026-12-21T09:15:00Z")
	})
	t.Run("finished between two ticks", func(t *testing.T) {
		m := begin(t, recurringSettings(t, nil))
		m.finishRun(m.e.runs[0], "done", started.Add(15*time.Minute))
		m.tick(started.Add(15*time.Minute + time.Second))
		m.wantRuns("build@2026-12-21T08:45:00Z")
		m.wantNext("build", "2026-12-21T09:15:00Z")
	})
	t.Run("finished just in time", func(t *testing.T) {
		m := begin(t, recurringSettings(t, nil))
		m.finishRun(m.e.runs[0], "done", started.Add(15*time.Minute-time.Second))
		m.tick(started.Add(15 * time.Minute))
		m.wantRuns("build@2026-12-21T08:45:00Z", "build@2026-12-21T09:00:00Z")
	})
	t.Run("finished long before an outage ended", func(t *testing.T) {
		m := begin(t, recurringSettings(t, nil))
		away := m.root + ".away"
		must(t, os.Rename(m.root, away))
		m.scan(started.Add(10 * time.Minute))
		m.tick(started.Add(15 * time.Minute))
		m.finishRun(m.e.runs[0], "done", started.Add(20*time.Minute)) // 09:05
		must(t, os.Rename(away, m.root))
		back := started.Add(50 * time.Minute)
		m.scan(back)
		m.tick(back) // Skips 09:00 only, because nothing was running at 09:15.
		m.tick(back)
		m.wantRuns("build@2026-12-21T08:45:00Z", "build@2026-12-21T09:15:00Z")
		m.wantNext("build", "2026-12-21T09:45:00Z")
	})
	t.Run("end of the run recorded after a restart", func(t *testing.T) {
		s := recurringSettings(t, nil)
		m := begin(t, s)
		transition(m.e.runs[0].Steps[0], "done", "", started.Add(time.Minute))
		must(t, m.e.persist(m.e.runs[0]))
		m.stop()
		m = manual(t, s)
		restart := instant(t, "2026-12-21T09:42:00Z")
		m.scan(restart)
		m.calculateAll()
		m.tick(restart)
		m.wantRuns("build@2026-12-21T08:45:00Z", "build@2026-12-21T09:00:00Z")
	})
	t.Run("unfinished across a restart", func(t *testing.T) {
		s := recurringSettings(t, nil)
		begin(t, s).stop()
		m := manual(t, s)
		restart := instant(t, "2026-12-21T09:42:00Z")
		m.scan(restart)
		m.calculateAll()
		m.tick(restart)
		m.wantNext("build", "2026-12-21T09:45:00Z")
		m.finishRun(m.e.runs[0], "done", restart)
		m.tick(restart.Add(time.Minute))
		m.wantRuns("build@2026-12-21T08:45:00Z")
	})
	t.Run("while the folder is being edited", func(t *testing.T) {
		m := begin(t, recurringSettings(t, nil))
		m.add("build", quarterHourly, "Edited")
		due := started.Add(15 * time.Minute)
		m.scan(due)
		m.tick(due) // Held, so the date is judged after the edit settles.
		m.wantNext("build", "2026-12-21T09:00:00Z")
		m.finishRun(m.e.runs[0], "done", due.Add(time.Second))
		m.settle(due.Add(2 * time.Second))
		m.tick(due.Add(3 * time.Second))
		m.wantRuns("build@2026-12-21T08:45:00Z")
		m.wantNext("build", "2026-12-21T09:15:00Z")
	})
	t.Run("script", func(t *testing.T) {
		m := manual(t, recurringSettings(t, nil))
		files := filesFor(settingsJSON("build", true, `{"type":"script"}`), "Work")
		files.Script = []byte("print(new Date(Date.parse(input.after) + 600000).toISOString())")
		writeSchedule(t, m.root, "build", files)
		m.settle(started.Add(-10*time.Minute - settleDelay))
		m.wantNext("build", "2026-12-21T08:45:00Z")
		m.tick(started)
		m.wantNext("build", "2026-12-21T08:55:00Z")
		m.tick(started.Add(12 * time.Minute)) // Asked again from the skipped moment.
		m.wantRuns("build@2026-12-21T08:45:00Z")
		m.wantNext("build", "2026-12-21T09:07:00Z")
	})
}

// Only its own run makes a schedule skip. Another one's run makes it wait.
func TestRecurringDispatchWaitsForOtherSchedule(t *testing.T) {
	m := manual(t, recurringSettings(t, nil))
	m.add("long", `{"type":"daily","at":"08:45"}`, "Work")
	m.add("build", quarterHourly, "Work")
	started := instant(t, "2026-12-21T08:45:00Z")
	m.settle(started.Add(-5 * time.Minute))
	m.tick(started) // Both are due and "build" sorts first.
	m.finishRun(m.e.runs[0], "done", started)
	m.tick(started)
	late := started.Add(40 * time.Minute)
	m.tick(late)
	m.wantState("build", "waiting", late)
	m.finishRun(m.e.runs[0], "done", late)
	m.tick(late)
	m.wantRuns("build@2026-12-21T08:45:00Z", "long@2026-12-21T08:45:00Z", "build@2026-12-21T09:00:00Z")
	m.wantNext("build", "2026-12-21T09:30:00Z")
}

func TestRecurringDispatchOrderAndSlot(t *testing.T) {
	m := manual(t, recurringSettings(t, nil))
	m.add("b-fast", `{"type":"interval","every":"1m","anchor":"2026-12-21T09:00:00Z"}`, "Work")
	m.add("a-same", `{"type":"interval","every":"1m","anchor":"2026-12-21T09:00:00Z"}`, "Work")
	m.add("c-older", `{"type":"daily","at":"08:59"}`, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	now := instant(t, "2026-12-21T09:05:00Z")
	for i := 0; i < 4; i++ {
		m.tick(now)
		for _, status := range []string{"waiting_for_budget", "retrying"} { // Both keep the slot.
			m.e.runs[0].Steps[0].Status = status
			m.e.runs[0].Steps[0].Next = now.Add(time.Hour)
			m.tick(now.Add(time.Second))
		}
		if len(m.e.runs) != i+1 {
			t.Fatalf("%d runs while one was unfinished", len(m.e.runs))
		}
		m.finishRun(m.e.runs[0], []string{"done", "failed", "canceled", "skipped"}[i], now)
		now = now.Add(time.Minute)
	}
	m.wantRuns("c-older@2026-12-21T08:59:00Z", "a-same@2026-12-21T09:00:00Z", "b-fast@2026-12-21T09:00:00Z", "a-same@2026-12-21T09:07:00Z")
}

func TestRecurringDispatchInboxFirst(t *testing.T) {
	for _, mode := range []string{"move", "keep", "copy"} {
		t.Run(mode, func(t *testing.T) {
			s := recurringSettings(t, func(c config) {
				c["schedule"]["days"] = []string{"Monday"}
				c["schedule"]["start"] = "17:00"
				c["schedule"]["stop_after"] = "17:30"
				c["folders"]["snapshot"] = mode
			})
			m := manual(t, s)
			m.add("build", quarterHourly, "Work")
			m.settle(instant(t, "2026-12-21T16:40:00Z"))
			m.tick(instant(t, "2026-12-21T16:45:00Z"))
			busy := m.e.runs[0]
			prompts(t, s, map[string]string{"1a-night.md": "Tonight"})
			five := instant(t, "2026-12-21T17:00:00Z")
			m.tick(five)
			m.tick(five.Add(time.Second))
			m.wantRuns("build@2026-12-21T16:45:00Z", "inbox")
			if m.e.slotOwner() != busy || m.e.runs[0].Steps[0].Status != "queued" {
				t.Fatal("the inbox snapshot did not wait for the recurring run")
			}
			if _, err := os.Stat(filepath.Join(s.folder("inbox"), "1a-night.md")); (err == nil) != (mode != "move") {
				t.Fatalf("snapshot mode %s: %v", mode, err)
			}
			if _, err := m.e.start(five); err == nil {
				t.Fatal("Run now started beside a waiting snapshot")
			}
			prompts(t, s, map[string]string{"1a-night.md": "Tomorrow"})
			m.stop()

			m = manual(t, s) // The snapshot survives a restart.
			m.scan(five.Add(2 * time.Second))
			if overview := m.e.recurringOverview(five); !overview["pending_inbox_at"].(time.Time).Equal(five) {
				t.Fatalf("overview: %v", overview)
			}
			m.finishRun(m.e.getRun(busy.ID), "done", five)
			inbox := m.e.unfinishedInbox()
			inbox.Paused = true
			m.tick(five.Add(time.Minute))
			m.wantRuns("build@2026-12-21T16:45:00Z", "inbox")
			if m.e.slotOwner() != inbox {
				t.Fatal("a recurring run overtook the inbox")
			}
			archived, err := os.ReadFile(filepath.Join(s.folder("archive"), inbox.ID, "1a-night.md"))
			must(t, err)
			if string(archived) != "Tonight" {
				t.Fatalf("the snapshot changed to %q", archived)
			}
			// Its own window still applies after the wait.
			m.tick(instant(t, "2026-12-21T17:31:00Z"))
			if inbox.Steps[0].Status != "not_started" || inbox.Finished.IsZero() {
				t.Fatalf("expired snapshot: %+v", inbox.Steps[0])
			}
		})
	}
}

func TestRecurringDispatchInboxWithoutRecurring(t *testing.T) {
	s := recurringSettings(t, func(c config) {
		c["recurring"]["enabled"] = false
		c["schedule"]["days"] = []string{"Monday"}
		c["schedule"]["start"] = "17:00"
	})
	m := manual(t, s)
	m.add("build", quarterHourly, "Work")
	prompts(t, s, map[string]string{"1a-night.md": "Tonight"})
	m.settle(instant(t, "2026-12-21T16:40:00Z"))
	m.wantState("build", "suspended", instant(t, "2026-12-21T16:40:00Z"))
	m.tick(instant(t, "2026-12-21T16:45:00Z"))
	m.wantRuns()
	five := instant(t, "2026-12-21T17:00:00Z")
	m.tick(five)
	if len(m.e.runs) != 1 || m.e.runs[0].Origin != nil || m.e.runs[0].Steps[0].Digest != "" {
		t.Fatalf("inbox run: %+v", m.e.runs)
	}
	// The same window never starts twice, even when the first run was quick.
	m.finishRun(m.e.runs[0], "done", five)
	prompts(t, s, map[string]string{"1a-later.md": "Later"})
	m.tick(five.Add(30 * time.Second))
	m.wantRuns("inbox")
}

func TestRecurringDispatchEdits(t *testing.T) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("review", quarterHourly, "First")
	start := instant(t, "2026-12-21T08:50:00Z")
	m.settle(start)
	due := instant(t, "2026-12-21T09:00:00Z")

	// An edit that no scan has seen yet must not run, in either version.
	write(t, filepath.Join(m.root, "review", schedulePromptFile), "Second")
	m.tick(due)
	m.wantRuns()
	if !m.items["review"].held {
		t.Fatal("a changed folder was not held")
	}
	m.scan(due.Add(100 * time.Millisecond))
	m.tick(due.Add(200 * time.Millisecond))
	m.wantRuns()
	m.scan(due.Add(time.Second))
	m.tick(due.Add(time.Second))
	m.wantRuns("review@2026-12-21T09:00:00Z")
	m.finishRun(m.e.runs[0], "done", due)

	// Changing the rule of a waiting occurrence drops it.
	m.add("review", `{"type":"daily","at":"12:00"}`, "Second")
	m.settle(instant(t, "2026-12-21T09:20:00Z"))
	m.wantNext("review", "2026-12-21T12:00:00Z")

	// Breaking the file withdraws the date, and a repair starts from then.
	write(t, filepath.Join(m.root, "review", scheduleSettingsFile), "{")
	m.settle(instant(t, "2026-12-21T11:00:00Z"))
	m.wantState("review", "invalid", start)
	m.tick(instant(t, "2026-12-21T12:00:00Z"))
	m.add("review", `{"type":"daily","at":"12:00"}`, "Second")
	m.settle(instant(t, "2026-12-21T12:30:00Z"))
	m.wantNext("review", "2026-12-22T12:00:00Z")

	// Removing the folder retires it. Its history and boundary stay.
	must(t, os.RemoveAll(filepath.Join(m.root, "review")))
	m.settle(instant(t, "2026-12-21T13:00:00Z"))
	m.tick(instant(t, "2026-12-22T12:00:00Z"))
	m.wantRuns("review@2026-12-21T09:00:00Z")
	if m.visible("review") != nil || !m.items["review"].record.Retired || m.items["review"].record.Consumed.IsZero() {
		t.Fatalf("retired: %+v", m.items["review"])
	}
	m.add("review", quarterHourly, "Again")
	m.settle(start) // The clock moved back before the first run.
	m.wantNext("review", "2026-12-21T09:15:00Z")
}

func TestRecurringDispatchOutage(t *testing.T) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("review", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	due := instant(t, "2026-12-21T09:00:00Z")
	away := m.root + ".away"
	must(t, os.Rename(m.root, away))
	m.scan(due)
	m.tick(due)
	m.wantRuns()
	m.wantState("review", "suspended", due)
	m.wantNext("review", "2026-12-21T09:00:00Z")
	must(t, os.Rename(away, m.root))
	m.scan(due.Add(time.Second))
	m.tick(due.Add(time.Second))
	m.wantRuns("review@2026-12-21T09:00:00Z")
}

func TestRecurringDispatchStateCannotBeSaved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("review", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	due := instant(t, "2026-12-21T09:00:00Z")
	must(t, os.Chmod(m.store.dir, 0500))
	defer os.Chmod(m.store.dir, 0750)
	m.tick(due)
	m.finishRun(m.e.runs[0], "done", due)
	m.tick(due.Add(20 * time.Minute))
	m.wantRuns("review@2026-12-21T09:00:00Z") // No second run while the cursor is unsaved.
	m.wantState("review", "suspended", due)
	must(t, os.Chmod(m.store.dir, 0750))
	m.scan(due.Add(21 * time.Minute))
	m.calculateAll()
	record, err := m.store.read("review")
	must(t, err)
	if !record.Consumed.Equal(due) {
		t.Fatalf("the cursor was not saved after the outage: %+v", record)
	}
}

func TestRecurringDispatchCrashBetweenRunAndCursor(t *testing.T) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("review", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	before, err := os.ReadFile(m.store.path("review"))
	must(t, err)
	due := instant(t, "2026-12-21T09:00:00Z")
	m.tick(due)
	m.finishRun(m.e.runs[0], "done", due)
	m.stop()
	// The run was committed, but the process died before saving the cursor.
	must(t, os.WriteFile(m.store.path("review"), before, 0600))
	for i := 0; i < 2; i++ {
		m = manual(t, s)
		m.scan(due.Add(time.Minute))
		m.calculateAll()
		m.tick(due.Add(time.Minute))
		m.wantRuns("review@2026-12-21T09:00:00Z")
		m.wantNext("review", "2026-12-21T09:15:00Z")
		m.stop()
	}
	// It died after archiving but before run.json, so nothing was admitted.
	must(t, os.Mkdir(filepath.Join(s.folder("archive"), "2026-12-21_0915"), 0750))
	m = manual(t, s)
	m.scan(due.Add(15 * time.Minute))
	m.tick(due.Add(15 * time.Minute))
	m.wantRuns("review@2026-12-21T09:00:00Z", "review@2026-12-21T09:15:00Z")
	if m.e.runs[0].ID != "2026-12-21_0915-2" {
		t.Fatalf("run ID %s reused an abandoned archive", m.e.runs[0].ID)
	}
}

func TestRecurringDispatchDamagedRecord(t *testing.T) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("review", quarterHourly, "Work")
	m.add("healthy", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	m.stop()
	write(t, m.store.path("review"), "{broken")
	m = manual(t, s)
	due := instant(t, "2026-12-21T09:00:00Z")
	m.settle(due)
	m.tick(due)
	m.wantRuns("healthy@2026-12-21T09:00:00Z")
	m.wantState("review", "blocked", due)
	if _, issue := m.state(m.items["review"], due); issue.Code != "state_unavailable" {
		t.Fatalf("issue: %+v", issue)
	}
	if b, err := os.ReadFile(m.store.path("review")); err != nil || string(b) != "{broken" {
		t.Fatalf("the damaged record was replaced: %s", b)
	}
}

func TestRecurringDispatchScriptPermissionAndFailure(t *testing.T) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	now := instant(t, "2026-12-18T08:00:00Z")
	script := func(id, source string) {
		writeSchedule(t, m.root, id, scheduleFiles{Settings: []byte(settingsJSON(id, true, `{"type":"script"}`)), Prompt: []byte("Work"), Script: []byte(source)})
	}
	script("adaptive", fridayScript)
	script("broken", "for (")
	m.add("build", quarterHourly, "Work")
	m.scan(now.Add(-time.Second))
	m.scan(now)
	m.calculateAll()
	m.wantNext("adaptive", "2026-12-18T11:00:00Z")
	m.wantState("broken", "blocked", now)
	m.wantState("build", "scheduled", now)

	m.e.s.values["recurring"]["scripts_enabled"] = false
	m.e.mu.Lock()
	m.refresh(now)
	m.e.mu.Unlock()
	m.wantState("adaptive", "blocked", now)
	m.wantNext("adaptive", "")
	m.wantNext("build", "2026-12-18T08:15:00Z")
}

func TestRecurringDispatchStaleCalculation(t *testing.T) {
	m := manual(t, recurringSettings(t, nil))
	m.add("review", quarterHourly, "Work")
	start := instant(t, "2026-12-21T08:50:00Z")
	m.scan(start)
	m.scan(start.Add(settleDelay))
	item := m.items["review"]
	old, reference := item.definition, item.record.Pending
	m.add("review", `{"type":"daily","at":"12:00"}`, "Work")
	m.settle(start.Add(time.Minute))
	m.finishCalculation(old, reference, instant(t, "2026-12-21T09:00:00Z"), nil)
	m.wantNext("review", "2026-12-21T12:00:00Z")
}

func TestRecurringDispatchArchiveTampering(t *testing.T) {
	s := recurringSettings(t, func(c config) { c["budget"]["max_retries"] = 0 })
	m := manual(t, s)
	m.add("review", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	due := instant(t, "2026-12-21T09:00:00Z")
	m.tick(due)
	r := m.e.runs[0]
	write(t, filepath.Join(s.folder("archive"), r.ID, schedulePromptFile), "Something else")
	r.Paused = false
	m.tick(due.Add(time.Second))
	m.e.tasks.Wait()
	if p := r.Steps[0]; p.Status != "failed" || !strings.Contains(p.Events[len(p.Events)-1].Note, "archived prompt changed") {
		t.Fatalf("a changed archive ran: %+v", p)
	}
}

func TestRecurringDispatchOnlyServiceSchedules(t *testing.T) {
	s := recurringSettings(t, nil)
	writeSchedule(t, s.folder("scheduled"), "fast", filesFor(settingsJSON("Fast", true, `{"type":"interval","every":"1s","anchor":"2026-01-01T00:00:00Z"}`), "---\nskip_report: true\n---\nWork"))
	e := engineFor(t, s) // As run-now opens it.
	time.Sleep(1200 * time.Millisecond)
	e.mu.Lock()
	count := len(e.runs)
	e.mu.Unlock()
	if count != 0 {
		t.Fatal("a command-line engine started a recurring prompt")
	}
	must(t, e.startRecurring())
	if _, err := lockFile(filepath.Join(s.folder("scheduled"), ".nightagent.lock")); !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatalf("a second service could own the scheduled folder: %v", err)
	}
	defer e.close()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		for _, r := range e.runs {
			if p := r.Steps[0]; p.Status == "done" && r.Origin.ScheduleID == "fast" && len(e.runs) > 1 {
				e.mu.Unlock()
				return
			}
		}
		e.mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the service did not complete two recurring runs")
}

// TestRecurringDispatchSurvivesKill kills a real service at awkward moments and
// checks that no occurrence ever ran twice.
func TestRecurringDispatchSurvivesKill(t *testing.T) {
	if file := os.Getenv("NIGHTAGENT_KILL_TEST_CONFIG"); file != "" {
		s, err := loadSettings(file)
		must(t, err)
		e, err := openEngine(s)
		must(t, err)
		must(t, e.startRecurring())
		time.Sleep(20 * time.Second)
		return
	}
	s := recurringSettings(t, nil)
	for _, id := range []string{"one", "two"} {
		writeSchedule(t, s.folder("scheduled"), id, filesFor(settingsJSON(id, true, `{"type":"interval","every":"1s","anchor":"2026-01-01T00:00:00Z"}`), "---\nskip_report: true\n---\nWork"))
	}
	stored, err := yaml.Marshal(s.stored)
	must(t, err)
	must(t, atomic(s.file, stored, 0600))
	for _, life := range []time.Duration{1300, 310, 570, 830, 1090} {
		child := exec.Command(os.Args[0], "-test.run=^TestRecurringDispatchSurvivesKill$")
		child.Env = append(os.Environ(), "NIGHTAGENT_KILL_TEST_CONFIG="+s.file)
		must(t, child.Start())
		time.Sleep(life * time.Millisecond)
		must(t, child.Process.Kill())
		child.Wait()
	}
	files, err := filepath.Glob(filepath.Join(s.folder("results"), "*", ".state", "run.json"))
	must(t, err)
	seen := map[string]string{}
	for _, file := range files {
		var r run
		b, err := os.ReadFile(file)
		must(t, err)
		must(t, json.Unmarshal(b, &r))
		if other, repeated := seen[r.Origin.OccurrenceID]; repeated {
			t.Fatalf("%s ran as both %s and %s", r.Origin.OccurrenceID, other, r.ID)
		}
		seen[r.Origin.OccurrenceID] = r.ID
	}
	if len(seen) < 2 {
		t.Fatalf("only %d runs were created, so the test proves nothing", len(seen))
	}
}

// A restart must not be mistaken for a crash. Real clocks have a finer precision
// than the saved cursor.
func TestRecurringDispatchRestartKeepsCursor(t *testing.T) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("review", `{"type":"daily","at":"12:00"}`, "Work")
	m.settle(instant(t, "2026-12-21T11:00:00Z"))
	admitted := instant(t, "2026-12-21T12:00:00Z").Add(123456789)
	m.tick(admitted)
	m.finishRun(m.e.runs[0], "done", admitted)
	m.add("review", `{"type":"daily","at":"14:00"}`, "Work")
	m.settle(instant(t, "2026-12-21T15:00:00Z"))
	m.wantNext("review", "2026-12-22T14:00:00Z")
	m.stop()
	m = manual(t, s)
	later := instant(t, "2026-12-21T16:00:00Z")
	m.settle(later)
	m.tick(later)
	m.wantNext("review", "2026-12-22T14:00:00Z")
	m.wantRuns("review@2026-12-21T12:00:00Z")
}

func TestRecurringDispatchRestartOnlyWritesChangedRuns(t *testing.T) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("review", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	due := instant(t, "2026-12-21T09:00:00Z")
	m.tick(due)
	r := m.e.runs[0]
	m.finishRun(r, "done", due)
	path := m.e.statePath(r.ID)
	before, err := os.Stat(path)
	must(t, err)
	m.stop()
	m = manual(t, s)
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatalf("a finished run was written again: %v", err)
	}
	m.e.runs[0].Steps[0].Status = "running"
	must(t, m.e.persist(m.e.runs[0]))
	m.stop()
	if m = manual(t, s); m.e.runs[0].Steps[0].Status != "queued" {
		t.Fatal("an interrupted step was not recovered")
	}
	b, err := os.ReadFile(path)
	must(t, err)
	if !strings.Contains(string(b), "Recovered after service restart") {
		t.Fatal("the recovery was not saved")
	}
}

func TestRecurringDispatchFailedRunLeavesNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	for _, blocked := range []string{"results", "responses"} {
		t.Run(blocked, func(t *testing.T) {
			s := recurringSettings(t, nil)
			m := manual(t, s)
			write(t, filepath.Join(s.folder("inbox"), "1a-work.md"), "Work")
			must(t, os.Chmod(s.folder(blocked), 0500))
			defer os.Chmod(s.folder(blocked), 0750)
			now := instant(t, "2026-12-21T17:00:00Z")
			if _, err := m.e.startScheduled(now); err == nil {
				t.Fatal("a run started without its folders")
			}
			for _, key := range []string{"archive", "results", "responses"} {
				if _, err := os.Stat(filepath.Join(s.folder(key), "2026-12-21_1700")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s was left behind: %v", key, err)
				}
			}
		})
	}
}
