package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	stdatomic "sync/atomic"
	"syscall"
	"testing"
	"time"
)

func sweepSettings(t *testing.T, days int, zone string) *settings {
	t.Helper()
	return quietSettings(t, func(c config) {
		c["history"]["keep_days"] = days
		if zone != "" {
			c["schedule"]["timezone"] = zone
		}
	})
}

// sweepSeedRun writes the state, archive, answer and report of an earlier run,
// then adds the loaded run to e. Tests may change the returned run afterwards.
func sweepSeedRun(t *testing.T, e *engine, id string, finished time.Time) *run {
	t.Helper()
	started := finished.Add(-time.Hour)
	if finished.IsZero() {
		started = time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	}
	st := &step{Name: "1a-work.md", Chain: "a", Slug: "work", Status: "done", Attempts: 1, Started: started, Finished: finished}
	r := &run{ID: id, Started: started, Finished: finished, Steps: []*step{st}, Trigger: "manual"}
	state := filepath.Dir(e.statePath(id))
	must(t, os.MkdirAll(state, 0750))
	b, err := json.Marshal(r)
	must(t, err)
	must(t, os.WriteFile(e.statePath(id), b, 0600))
	must(t, os.MkdirAll(filepath.Join(e.s.folder("archive"), id), 0700))
	must(t, os.WriteFile(archivedPath(e.s, id, st.Name), []byte("Prompt for "+id), 0600))
	must(t, os.WriteFile(filepath.Join(e.s.folder("results"), id, outputName(st.Name, ".md")), []byte("Answer for "+id), 0600))
	must(t, os.MkdirAll(filepath.Join(e.s.folder("responses"), id), 0750))
	must(t, os.WriteFile(filepath.Join(e.s.folder("responses"), id, outputName(st.Name, ".html")), []byte("Report for "+id), 0600))
	e.runs = append(e.runs, r)
	return r
}

func sweepKept(s *settings, id string) bool {
	_, err := os.Stat(filepath.Join(s.folder("archive"), id))
	return err == nil
}

func sweepStoredRun(t *testing.T, e *engine, id string) run {
	t.Helper()
	b, err := os.ReadFile(e.statePath(id))
	must(t, err)
	var r run
	must(t, json.Unmarshal(b, &r))
	return r
}

func TestHistorySweep(t *testing.T) {
	t.Run("zero", func(t *testing.T) {
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 0, "UTC")
		e := idleEngine(t, s)
		r := sweepSeedRun(t, e, "ancient", now.AddDate(-10, 0, 0))
		writeHistorySince(t, s, "not a time") // Zero does not need the grace marker.
		leftover := filepath.Join(s.folder("archive"), ".removing-zero")
		must(t, os.MkdirAll(leftover, 0700))
		must(t, os.WriteFile(filepath.Join(leftover, "prompt.md"), []byte("leftover"), 0600))
		e.removeOldPrompts(now)
		if !sweepKept(s, r.ID) || r.Archive != nil {
			t.Fatal("history.keep_days 0 removed an archive")
		}
		if _, err := os.Stat(leftover); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("history.keep_days 0 left a crashed removal: %v", err)
		}
	})

	t.Run("edges", func(t *testing.T) {
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 7, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		exact := sweepSeedRun(t, e, "exact", now.AddDate(0, 0, -7))
		young := sweepSeedRun(t, e, "minute-young", now.AddDate(0, 0, -7).Add(time.Minute))
		old := sweepSeedRun(t, e, "minute-old", now.AddDate(0, 0, -7).Add(-time.Minute))
		e.removeOldPrompts(now)
		if sweepKept(s, exact.ID) || sweepKept(s, old.ID) || !sweepKept(s, young.ID) {
			t.Fatal("the exact retention boundary removed the wrong runs")
		}
		if exact.Archive == nil || old.Archive == nil || young.Archive != nil {
			t.Fatalf("archive states: exact=%+v old=%+v young=%+v", exact.Archive, old.Archive, young.Archive)
		}
		for _, path := range []string{
			filepath.Join(s.folder("results"), exact.ID, "1a-work.md"),
			filepath.Join(s.folder("responses"), exact.ID, "1a-work.html"),
		} {
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("retention removed an answer or report: %v", err)
			}
		}
		stored := sweepStoredRun(t, e, exact.ID)
		if stored.Archive == nil || stored.Archive.State != "removed" || stored.Archive.KeepDays != 7 || !stored.Archive.At.Equal(now) {
			t.Fatalf("stored archive state: %+v", stored.Archive)
		}
	})

	t.Run("dst", func(t *testing.T) {
		for _, c := range []struct {
			name  string
			end   string
			hours time.Duration
		}{
			{"fall", "2026-10-24T17:30:00+03:00", 25 * time.Hour},
			{"spring", "2027-03-25T17:30:00+02:00", 23 * time.Hour},
		} {
			t.Run(c.name, func(t *testing.T) {
				s := sweepSettings(t, 1, "Asia/Jerusalem")
				e := idleEngine(t, s)
				ended, err := time.Parse(time.RFC3339, c.end)
				must(t, err)
				due := ended.In(s.zone).AddDate(0, 0, 1)
				if due.Sub(ended) != c.hours {
					t.Fatalf("the fixture crosses %s, got %s", c.hours, due.Sub(ended))
				}
				writeHistorySince(t, s, "2020-01-01T00:00:00Z")
				r := sweepSeedRun(t, e, c.name, ended)
				e.removeOldPrompts(due.Add(-time.Nanosecond))
				if !sweepKept(s, r.ID) {
					t.Fatal("the archive went before its local wall-clock time")
				}
				e.removeOldPrompts(due)
				if sweepKept(s, r.ID) {
					t.Fatal("the archive stayed at its local wall-clock time")
				}
			})
		}
	})

	t.Run("jump", func(t *testing.T) {
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		done := sweepSeedRun(t, e, "done", now.AddDate(0, 0, -5))
		working := sweepSeedRun(t, e, "working", time.Time{})
		working.Steps[0].Status = "running"
		e.removeOldPrompts(now)
		if sweepKept(s, done.ID) || !sweepKept(s, working.ID) || working.Archive != nil {
			t.Fatal("a forward jump did not remove only finished runs")
		}
	})

	t.Run("back", func(t *testing.T) {
		ended := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
		due := ended.AddDate(0, 0, 3)
		s := sweepSettings(t, 3, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		r := sweepSeedRun(t, e, "clock-back", ended)
		e.removeOldPrompts(due.Add(-time.Minute))
		e.removeOldPrompts(due.Add(-time.Hour))
		if !sweepKept(s, r.ID) {
			t.Fatal("a clock moving back made the run due")
		}
		e.removeOldPrompts(due)
		if sweepKept(s, r.ID) {
			t.Fatal("the run did not become due at its absolute removal time")
		}
	})

	t.Run("grace", func(t *testing.T) {
		since := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 7, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, since.Format(time.RFC3339))
		r := sweepSeedRun(t, e, "pre-upgrade", since.AddDate(-1, 0, 0))
		e.removeOldPrompts(since.AddDate(0, 0, 7).Add(-time.Minute))
		if !sweepKept(s, r.ID) {
			t.Fatal("a pre-upgrade copy did not get the full grace period")
		}
		e.removeOldPrompts(since.AddDate(0, 0, 7))
		if sweepKept(s, r.ID) {
			t.Fatal("a pre-upgrade copy stayed after the grace period")
		}
	})

	t.Run("marker", func(t *testing.T) {
		t.Run("unreadable", func(t *testing.T) {
			got := captureEvents(t)
			now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
			s := sweepSettings(t, 1, "UTC")
			e := idleEngine(t, s)
			r := sweepSeedRun(t, e, "marker-bad", now.AddDate(-1, 0, 0))
			writeHistorySince(t, s, "not a time")
			e.removeOldPrompts(now)
			if !sweepKept(s, r.ID) || r.Archive != nil {
				t.Fatal("a broken marker allowed removal")
			}
			failed := got.named("history.remove_failed")
			marker := filepath.Join(s.folder("results"), historySinceFile)
			if len(failed) != 1 || !is(failed[0], "runs", 0) || !is(failed[0], "paths", []string{marker}) {
				t.Fatalf("marker failure: %+v", failed)
			}
		})
		t.Run("unwritable", func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root ignores folder permissions")
			}
			got := captureEvents(t)
			now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
			s := sweepSettings(t, 1, "UTC")
			e := idleEngine(t, s)
			r := sweepSeedRun(t, e, "marker-unwritable", now.AddDate(-1, 0, 0))
			must(t, os.Chmod(s.folder("results"), 0500))
			defer os.Chmod(s.folder("results"), 0750)
			e.removeOldPrompts(now)
			if !sweepKept(s, r.ID) || r.Archive != nil {
				t.Fatal("an unwritable marker allowed removal")
			}
			if failed := got.named("history.remove_failed"); len(failed) != 1 {
				t.Fatalf("unwritable marker failures: %+v", failed)
			}
		})
	})

	t.Run("unfinished", func(t *testing.T) {
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		var protected []*run
		for _, state := range []struct {
			id, status string
			paused     bool
		}{
			{"running", "running", false},
			{"waiting", "waiting", false},
			{"paused", "queued", true},
			{"recovered", "queued", false},
		} {
			r := sweepSeedRun(t, e, state.id, time.Time{})
			r.Steps[0].Status, r.Paused = state.status, state.paused
			protected = append(protected, r)
		}
		worker := sweepSeedRun(t, e, "has-worker", now.AddDate(0, 0, -5))
		e.workers[job{worker.ID, worker.Steps[0].Name}] = func() {}
		protected = append(protected, worker)
		due := sweepSeedRun(t, e, "finished-control", now.AddDate(0, 0, -5))
		e.removeOldPrompts(now)
		for _, r := range protected {
			if !sweepKept(s, r.ID) || r.Archive != nil {
				t.Fatalf("unfinished or working run %s was swept", r.ID)
			}
		}
		if sweepKept(s, due.ID) || due.Archive == nil {
			t.Fatal("the finished control run was not swept")
		}
	})

	t.Run("retry refused", func(t *testing.T) {
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		due := sweepSeedRun(t, e, "retry-due", now.AddDate(0, 0, -2))
		young := sweepSeedRun(t, e, "retry-young", now)
		missing := sweepSeedRun(t, e, "retry-missing", now)
		must(t, os.Remove(archivedPath(s, missing.ID, missing.Steps[0].Name)))
		e.removeOldPrompts(now)
		for _, action := range []string{"retry", "rerun"} {
			response := send(e, "POST", "/api/runs/"+due.ID+"/1a-work.md/"+action, "{}", nil)
			if response.Code != 409 || !strings.Contains(response.Body.String(), "were removed 1 days after it ended") {
				t.Errorf("%s after removal answered %d %s", action, response.Code, response.Body)
			}
		}
		response := send(e, "POST", "/api/runs/"+missing.ID+"/1a-work.md/retry", "{}", nil)
		if response.Code != 409 || !strings.Contains(response.Body.String(), "is missing from the archive") {
			t.Errorf("missing copy answered %d %s", response.Code, response.Body)
		}
		response = send(e, "POST", "/api/runs/"+young.ID+"/1a-work.md/retry", "{}", nil)
		if response.Code != 200 {
			t.Errorf("retry before removal answered %d %s", response.Code, response.Body)
		}
	})

	t.Run("retry refuses a copy that is not a file", func(t *testing.T) {
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		elsewhere := filepath.Join(t.TempDir(), "elsewhere.md")
		write(t, elsewhere, "Not the archived prompt")
		for kind, replace := range map[string]func(path string) error{
			"folder": func(path string) error { return os.Mkdir(path, 0700) },
			"link":   func(path string) error { return os.Symlink(elsewhere, path) },
			"fifo":   func(path string) error { return syscall.Mkfifo(path, 0600) },
		} {
			r := sweepSeedRun(t, e, "not-a-file-"+kind, now)
			copied := archivedPath(s, r.ID, r.Steps[0].Name)
			must(t, os.Remove(copied))
			must(t, replace(copied))
			response := send(e, "POST", "/api/runs/"+r.ID+"/1a-work.md/retry", "{}", nil)
			if response.Code != 409 || !strings.Contains(response.Body.String(), "is not a file") {
				t.Errorf("a copy that is a %s answered %d %s", kind, response.Code, response.Body)
			}
			for _, path := range []string{
				filepath.Join(s.folder("results"), r.ID, "1a-work.md"),
				filepath.Join(s.folder("responses"), r.ID, "1a-work.html"),
			} {
				if _, err := os.Stat(path); err != nil {
					t.Errorf("a refused retry of a %s copy removed %s: %v", kind, path, err)
				}
			}
		}
	})

	t.Run("retry refuses a copy it cannot open", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores file permissions")
		}
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		r := sweepSeedRun(t, e, "unreadable-copy", now)
		must(t, os.Chmod(archivedPath(s, r.ID, r.Steps[0].Name), 0))
		for _, action := range []string{"retry", "rerun"} {
			response := send(e, "POST", "/api/runs/"+r.ID+"/1a-work.md/"+action, "{}", nil)
			if response.Code != 409 || !strings.Contains(response.Body.String(), "the copy of 1a-work.md cannot be read") {
				t.Errorf("%s of an unreadable copy answered %d %s", action, response.Code, response.Body)
			}
		}
		for _, path := range []string{
			filepath.Join(s.folder("results"), r.ID, "1a-work.md"),
			filepath.Join(s.folder("responses"), r.ID, "1a-work.html"),
		} {
			if _, err := os.Stat(path); err != nil {
				t.Errorf("a refused retry of an unreadable copy removed %s: %v", path, err)
			}
		}
	})

	t.Run("race", func(t *testing.T) {
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		r := sweepSeedRun(t, e, "race", now.AddDate(0, 0, -2))
		previous := renameArchive
		entered, release := make(chan struct{}, 1), make(chan struct{})
		renameArchive = func(old, new string) error {
			select {
			case entered <- struct{}{}:
			case <-time.After(5 * time.Second):
				return errors.New("test timed out reporting the archive rename")
			}
			select {
			case <-release:
			case <-time.After(5 * time.Second):
				return errors.New("test timed out waiting to release the archive rename")
			}
			return previous(old, new)
		}
		t.Cleanup(func() { renameArchive = previous })
		swept := make(chan struct{})
		go func() { e.removeOldPrompts(now); close(swept) }()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("the sweep did not reach the archive rename")
		}
		type reply struct {
			code int
			body string
		}
		retried := make(chan reply, 1)
		go func() {
			response := send(e, "POST", "/api/runs/"+r.ID+"/1a-work.md/retry", "{}", nil)
			retried <- reply{response.Code, response.Body.String()}
		}()
		select {
		case answer := <-retried:
			t.Fatalf("retry crossed the locked rename: %+v", answer)
		case <-time.After(50 * time.Millisecond):
		}
		close(release)
		select {
		case <-swept:
		case <-time.After(5 * time.Second):
			t.Fatal("the retention round did not finish after the archive rename")
		}
		var answer reply
		select {
		case answer = <-retried:
		case <-time.After(5 * time.Second):
			t.Fatal("the retry did not answer after the archive rename")
		}
		if answer.code != 409 || !strings.Contains(answer.body, "were removed") {
			t.Fatalf("serialized retry: %+v", answer)
		}
	})

	t.Run("crash", func(t *testing.T) {
		t.Run("after mark before rename", func(t *testing.T) {
			now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
			s := sweepSettings(t, 1, "UTC")
			e := idleEngine(t, s)
			writeHistorySince(t, s, "2020-01-01T00:00:00Z")
			r := sweepSeedRun(t, e, "marked", now.AddDate(0, 0, -2))
			previous := renameArchive
			renameArchive = func(string, string) error { return errors.New("simulated stop before rename") }
			e.removeOldPrompts(now)
			renameArchive = previous
			if r.Archive == nil || !sweepKept(s, r.ID) {
				t.Fatal("the mark or original archive did not survive the failed rename")
			}
			e.removeOldPrompts(now)
			if sweepKept(s, r.ID) {
				t.Fatal("the next round did not finish a marked run")
			}
		})
		t.Run("after rename before delete", func(t *testing.T) {
			now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
			s := sweepSettings(t, 1, "UTC")
			e := idleEngine(t, s)
			writeHistorySince(t, s, "2020-01-01T00:00:00Z")
			r := sweepSeedRun(t, e, "renamed", now.AddDate(0, 0, -2))
			previous := removeArchive
			removeArchive = func(string) error { return errors.New("simulated stop before delete") }
			e.removeOldPrompts(now)
			removeArchive = previous
			removing := filepath.Join(s.folder("archive"), ".removing-"+r.ID)
			if _, err := os.Stat(removing); err != nil || r.Archive == nil {
				t.Fatalf("renamed archive did not survive: %v", err)
			}
			e.removeOldPrompts(now)
			if _, err := os.Stat(removing); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the next round left %s: %v", removing, err)
			}
		})
		t.Run("during delete", func(t *testing.T) {
			now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
			s := sweepSettings(t, 1, "UTC")
			e := idleEngine(t, s)
			writeHistorySince(t, s, "2020-01-01T00:00:00Z")
			r := sweepSeedRun(t, e, "partial", now.AddDate(0, 0, -2))
			extra := filepath.Join(s.folder("archive"), r.ID, "2a-more.md")
			must(t, os.WriteFile(extra, []byte("More"), 0600))
			previous := removeArchive
			var once stdatomic.Bool
			removeArchive = func(path string) error {
				if once.CompareAndSwap(false, true) {
					must(t, os.Remove(filepath.Join(path, "1a-work.md")))
					return errors.New("simulated interrupted delete")
				}
				return errors.New("simulated interrupted delete")
			}
			e.removeOldPrompts(now)
			removeArchive = previous
			if !once.Load() || r.Archive == nil {
				t.Fatal("the interrupted deletion hook was not reached after the run was marked")
			}
			e.removeOldPrompts(now)
			if _, err := os.Stat(filepath.Join(s.folder("archive"), ".removing-"+r.ID)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("partial removal was not resumed: %v", err)
			}
		})
		t.Run("folder gone without mark", func(t *testing.T) {
			got := captureEvents(t)
			now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
			s := sweepSettings(t, 1, "UTC")
			e := idleEngine(t, s)
			writeHistorySince(t, s, "2020-01-01T00:00:00Z")
			r := sweepSeedRun(t, e, "already-gone", now.AddDate(0, 0, -2))
			must(t, os.RemoveAll(filepath.Join(s.folder("archive"), r.ID)))
			e.removeOldPrompts(now)
			if r.Archive == nil || len(got.named("history.removed")) != 0 {
				t.Fatalf("missing folder: state=%+v removed=%+v", r.Archive, got.named("history.removed"))
			}
		})
	})

	t.Run("save fails", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores folder permissions")
		}
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		r := sweepSeedRun(t, e, "save-fails", now.AddDate(0, 0, -2))
		state := filepath.Dir(e.statePath(r.ID))
		must(t, os.Chmod(state, 0500))
		defer os.Chmod(state, 0750)
		e.removeOldPrompts(now)
		if e.fault == nil || r.Archive != nil || !sweepKept(s, r.ID) {
			t.Fatalf("failed save: fault=%v archive=%+v kept=%v", e.fault, r.Archive, sweepKept(s, r.ID))
		}
	})

	t.Run("remove fails", func(t *testing.T) {
		got := captureEvents(t)
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		for i := 0; i < 7; i++ {
			sweepSeedRun(t, e, fmt.Sprintf("stuck-%d", i), now.AddDate(0, 0, -2))
		}
		previous := removeArchive
		removeArchive = func(string) error { return errors.New("archive is read-only") }
		t.Cleanup(func() { removeArchive = previous })
		e.removeOldPrompts(now)
		failed := got.named("history.remove_failed")
		if len(failed) != 1 || !is(failed[0], "runs", 7) || len(textList(failed[0].Data["paths"])) != 5 {
			t.Fatalf("remove failure: %+v", failed)
		}
	})

	t.Run("leftovers", func(t *testing.T) {
		got := captureEvents(t)
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 0, "UTC")
		e := idleEngine(t, s)
		archive := s.folder("archive")
		for _, name := range []string{".snapshot-old", ".snapshot-young", ".removing-crashed", "unknown"} {
			path := filepath.Join(archive, name)
			must(t, os.MkdirAll(path, 0700))
			must(t, os.WriteFile(filepath.Join(path, "prompt.md"), []byte(name), 0600))
		}
		old := now.Add(-25 * time.Hour)
		must(t, os.Chtimes(filepath.Join(archive, ".snapshot-old"), old, old))
		must(t, os.Chtimes(filepath.Join(archive, ".snapshot-young"), now.Add(-23*time.Hour), now.Add(-23*time.Hour)))
		e.removeOldPrompts(now)
		for _, name := range []string{".snapshot-old", ".removing-crashed"} {
			if _, err := os.Stat(filepath.Join(archive, name)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("leftover %s stayed: %v", name, err)
			}
		}
		for _, name := range []string{".snapshot-young", "unknown"} {
			if _, err := os.Stat(filepath.Join(archive, name)); err != nil {
				t.Errorf("kept folder %s went: %v", name, err)
			}
		}
		removed := got.named("history.removed")
		if len(removed) != 1 || !is(removed[0], "runs", 1) || !is(removed[0], "keep_days", 0) {
			t.Fatalf("leftover removal: %+v", removed)
		}
	})

	t.Run("batches", func(t *testing.T) {
		if defaultSweepBatchSize != 50 || defaultSweepMaxBatches != 10 {
			t.Fatalf("the product sweep limits are %d by %d", defaultSweepBatchSize, defaultSweepMaxBatches)
		}
		previousSize, previousBatches := sweepBatchSize, sweepMaxBatches
		sweepBatchSize, sweepMaxBatches = 2, 3
		t.Cleanup(func() { sweepBatchSize, sweepMaxBatches = previousSize, previousBatches })
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		runs := 2*sweepBatchSize*sweepMaxBatches + 1
		for i := 0; i < runs; i++ {
			sweepSeedRun(t, e, fmt.Sprintf("bulk-%04d", i), now.Add(-time.Duration(2000-i)*time.Minute))
		}
		previousRename, previousRemove := renameArchive, removeArchive
		var renamed, sinceRemove, largest stdatomic.Int64
		renameArchive = func(old, new string) error {
			renamed.Add(1)
			sinceRemove.Add(1)
			return previousRename(old, new)
		}
		removeArchive = func(path string) error {
			count := sinceRemove.Swap(0)
			for old := largest.Load(); count > old && !largest.CompareAndSwap(old, count); old = largest.Load() {
			}
			if !e.mu.TryLock() {
				t.Error("archive deletion ran while the engine lock was held")
			} else {
				e.mu.Unlock()
			}
			return previousRemove(path)
		}
		t.Cleanup(func() { renameArchive, removeArchive = previousRename, previousRemove })
		e.removeOldPrompts(now)
		perRound := int64(sweepBatchSize * sweepMaxBatches)
		if renamed.Load() != perRound || largest.Load() > int64(sweepBatchSize) {
			t.Fatalf("first round renamed %d runs, largest lock batch %d", renamed.Load(), largest.Load())
		}
		removed := 0
		for _, r := range e.runs {
			if r.Archive != nil {
				removed++
			}
		}
		if removed != int(perRound) {
			t.Fatalf("first round marked %d of %d runs", removed, runs)
		}
		for i := 0; i < int(perRound); i++ {
			if e.getRun(fmt.Sprintf("bulk-%04d", i)).Archive == nil {
				t.Fatalf("old run bulk-%04d was not in the first round", i)
			}
		}
		e.removeOldPrompts(now)
		if renamed.Load() != 2*perRound {
			t.Fatalf("the next round did not resume at %d: %d total", perRound, renamed.Load())
		}
	})

	t.Run("settings saved meanwhile", func(t *testing.T) {
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		for i := 0; i < 2*sweepBatchSize; i++ {
			sweepSeedRun(t, e, fmt.Sprintf("saved-%03d", i), now.AddDate(0, 0, -2))
		}
		forever := *s
		forever.values = cloneConfig(s.values)
		forever.values["history"]["keep_days"] = 0
		previous := removeArchive
		var saved stdatomic.Bool
		removeArchive = func(path string) error {
			// The operator saves keep_days 0 while the first batch is deleted outside the lock.
			if saved.CompareAndSwap(false, true) {
				e.mu.Lock()
				e.s = &forever
				e.mu.Unlock()
			}
			return previous(path)
		}
		t.Cleanup(func() { removeArchive = previous })
		e.removeOldPrompts(now)
		e.removeOldPrompts(now)
		marked := 0
		for _, r := range e.runs {
			if r.Archive != nil {
				marked++
			} else if !sweepKept(s, r.ID) {
				t.Fatalf("run %s lost its copies without a mark", r.ID)
			}
		}
		if marked != sweepBatchSize {
			t.Fatalf("%d runs lost their copies, want only the %d marked before keep_days became 0", marked, sweepBatchSize)
		}
	})

	t.Run("unreadable state", func(t *testing.T) {
		got := captureEvents(t)
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		missing := sweepSeedRun(t, e, "state-missing", now.AddDate(0, 0, -2))
		malformed := sweepSeedRun(t, e, "state-malformed", now.AddDate(0, 0, -2))
		must(t, os.Remove(e.statePath(missing.ID)))
		must(t, os.WriteFile(e.statePath(malformed.ID), []byte("{"), 0600))
		e.removeOldPrompts(now)
		if !sweepKept(s, missing.ID) || !sweepKept(s, malformed.ID) || missing.Archive != nil || malformed.Archive != nil {
			t.Fatal("a run with unreadable state lost its prompt copy")
		}
		failed := got.named("history.remove_failed")
		if len(failed) != 1 || !is(failed[0], "runs", 2) {
			t.Fatalf("unreadable state failures: %+v", failed)
		}
	})
}

func TestHistorySweepEndToEnd(t *testing.T) {
	got := captureEvents(t)
	s := sweepSettings(t, 1, "UTC")
	e, id := startNight(t, s, map[string]string{"1a-original.md": "Original prompt\n"})
	r := finish(t, e, id, ended)
	if r.Steps[0].Status != "done" || string(archiveBytes(t, s, id, "1a-original.md")) != "Original prompt\n" {
		t.Fatalf("finished run before retention: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(s.folder("inbox"), "1a-original.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("move mode left the original in the inbox: %v", err)
	}
	report := filepath.Join(s.folder("responses"), id, "1a-original.html")
	must(t, os.MkdirAll(filepath.Dir(report), 0750))
	must(t, os.WriteFile(report, []byte("Report"), 0600))
	now := time.Now().UTC().Truncate(time.Second)
	locked(e, id, func(r *run) {
		r.Finished = now.AddDate(0, 0, -2)
		r.Steps[0].Finished = r.Finished
		must(t, e.persist(r))
	})
	writeHistorySince(t, s, now.AddDate(0, 0, -10).Format(time.RFC3339))
	e.removeOldPrompts(now)
	if sweepKept(s, id) {
		t.Fatal("the due prompt copy stayed")
	}
	for _, path := range []string{
		filepath.Join(s.folder("results"), id, "1a-original.md"),
		report,
		e.statePath(id),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("retention removed a result: %v", err)
		}
	}
	response := send(e, "GET", "/api/history/"+id+"/1a-original.md/raw", "", nil)
	if response.Code != 410 || !strings.Contains(response.Body.String(), "prompt_removed") {
		t.Fatalf("removed prompt read answered %d %s", response.Code, response.Body)
	}
	removed := got.named("history.removed")
	if len(removed) != 1 || !is(removed[0], "runs", 1) || !is(removed[0], "files", 1) || !is(removed[0], "bytes", len("Original prompt\n")) || !is(removed[0], "keep_days", 1) {
		t.Fatalf("removed event: %+v", removed)
	}
}
