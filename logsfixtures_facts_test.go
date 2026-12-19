package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// checkNightFacts finds the answer to each of the ten questions of tests.md,
// section 6, by a plain look at the files.
func checkNightFacts(t *testing.T, records []nightRecord, runs []nightRun) {
	named := func(event string) []nightRecord {
		var found []nightRecord
		for _, r := range records {
			if r.Event == event {
				found = append(found, r)
			}
		}
		return found
	}
	const night = "2026-12-18_1700"
	t.Run("1 why 02a-refactor failed", func(t *testing.T) {
		session := nightFile(t, "results", night, ".state", "02a-refactor.md.log")
		for _, want := range []string{`"command":"npm test"`, "Exit code 1", "Cannot find module './legacy-cart'"} {
			if !strings.Contains(session, want) {
				t.Errorf("the session lacks %s", want)
			}
		}
		failed := named("step.failed")
		if len(failed) != 1 || failed[0].Step != "02a-refactor.md" || failed[0].number("attempts") != 4 || failed[0].number("exit_code") != 1 {
			t.Errorf("step.failed: %+v", failed)
		}
	})
	t.Run("2 the longest step", func(t *testing.T) {
		longest, seconds := "", -1
		for _, r := range append(named("step.done"), named("step.failed")...) {
			if n := r.number("duration_s"); n > seconds {
				longest, seconds = r.Step, n
			}
		}
		if longest != "03b-docs.md" || seconds != 112*60 {
			t.Errorf("longest %s, %d s", longest, seconds)
		}
	})
	t.Run("3 time lost to usage limits", func(t *testing.T) {
		waits, lost := named("step.waiting"), time.Duration(0)
		for _, r := range waits {
			retry, _ := time.Parse(recordTimeLayout, fieldText(r.Data["retry_at"]))
			lost += retry.Sub(r.Time)
			if r.Step != "01a-tests.md" {
				t.Errorf("%s waited", r.Step)
			}
		}
		if len(waits) != 2 || lost.Round(time.Second) != 10*time.Minute {
			t.Errorf("%d waits, %v lost", len(waits), lost)
		}
	})
	t.Run("4 the nightly start", func(t *testing.T) {
		var nightly []nightRecord
		for _, r := range named("schedule.triggered") {
			if r.Data["kind"] == "nightly" {
				nightly = append(nightly, r)
			}
		}
		if len(nightly) != 1 || nightly[0].Data["due_at"] != "2026-12-18T15:00:00.000Z" || nightly[0].number("late_s") != 3 || !strings.HasPrefix(nightly[0].local(t), "2026-12-18 17:00:03") {
			t.Errorf("nightly starts: %+v", nightly)
		}
	})
	t.Run("5 weekly-audit", func(t *testing.T) {
		for _, r := range records {
			if r.Schedule == "weekly-audit" && r.Event == "schedule.triggered" {
				t.Errorf("weekly-audit ran: %s", r.line)
			}
		}
		failed := named("schedule.eval_failed")
		if len(failed) != 1 || failed[0].Schedule != "weekly-audit" || failed[0].Data["code"] != "script_timeout" || failed[0].Data["effect"] != "blocked" {
			t.Errorf("schedule.eval_failed: %+v", failed)
		}
	})
	t.Run("6 the model server", func(t *testing.T) {
		zone, _ := time.LoadLocation(nightZone)
		from, to := time.Date(2026, 12, 18, 21, 10, 0, 0, zone), time.Date(2026, 12, 18, 21, 41, 0, 0, zone)
		times := 0
		for _, r := range records {
			if r.Data["status"] != json.Number("503") {
				continue
			}
			if r.Event != "report.failed" {
				t.Errorf("another 503: %s", r.line)
			}
			times++
			if r.Repeats > 0 {
				times += r.Repeats - 1
			}
			for _, at := range []time.Time{r.Time, r.Since, r.Until} {
				if !at.IsZero() && (at.Before(from) || !at.Before(to)) {
					t.Errorf("a 503 at %v", at.In(zone))
				}
			}
		}
		if times != 7 {
			t.Errorf("HTTP 503 %d times, want 7", times)
		}
	})
	t.Run("7 what 01a-tests changed", func(t *testing.T) {
		session := nightFile(t, "results", night, ".state", "01a-tests.md.log")
		for _, file := range []string{"src/cart.js", "src/cart.test.js"} {
			if !strings.Contains(session, file) {
				t.Errorf("the session lacks %s", file)
			}
		}
		for _, r := range records {
			if strings.Contains(r.line, "cart.test.js") {
				t.Errorf("a record names the file, so the session is not needed: %s", r.line)
			}
		}
	})
	t.Run("8 Git errors", func(t *testing.T) {
		var found []string
		for _, r := range records {
			if r.Event == "step.diff_failed" || r.Event == "worktree.kept" || r.Data["git"] != nil {
				found = append(found, fmt.Sprintf("%s %d", r.Event, r.number("count")))
			}
		}
		if want := []string{"step.diff_failed -1", "worktree.kept 2"}; !reflect.DeepEqual(found, want) {
			t.Errorf("Git errors %v, want %v", found, want)
		}
	})
	t.Run("9 tokens of the reports", func(t *testing.T) {
		tokens := 0
		for _, r := range named("report.ready") {
			tokens += max(r.number("prompt_tokens"), 0) + max(r.number("completion_tokens"), 0)
		}
		if tokens != 48210 {
			t.Errorf("reports used %d tokens", tokens)
		}
	})
	t.Run("10 nobody failed to log in", func(t *testing.T) {
		for _, r := range records {
			if r.Event == "login.refused" || strings.Contains(r.line, "wrong name or password") {
				t.Errorf("a failed login: %s", r.line)
			}
		}
	})
}
