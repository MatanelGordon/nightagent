package main

import "testing"

func TestAfterParents(t *testing.T) {
	for _, tc := range []struct {
		name     string
		requires bool
		ends     []string
		want     parentsVerdict
		at       int
	}{
		{"no parents", false, nil, verdictRun, -1},
		{"no parents, requires success", true, nil, verdictRun, -1},
		{"done", false, []string{"done"}, verdictRun, -1},
		{"done, requires success", true, []string{"done"}, verdictRun, -1},
		{"failed runs by default", false, []string{"failed"}, verdictRun, -1},
		{"failed, requires success", true, []string{"failed"}, verdictSkip, 0},
		{"canceled", false, []string{"canceled"}, verdictSkip, 0},
		{"canceled, requires success", true, []string{"canceled"}, verdictSkip, 0},
		{"skipped", false, []string{"skipped"}, verdictSkip, 0},
		{"skipped, requires success", true, []string{"skipped"}, verdictSkip, 0},
		{"not started", false, []string{"not_started"}, verdictWait, -1},
		{"not started, requires success", true, []string{"not_started"}, verdictWait, -1},
		{"moved", false, []string{"moved"}, verdictWait, -1},
		{"moved, requires success", true, []string{"moved"}, verdictWait, -1},
		{"queued", false, []string{""}, verdictWait, -1},
		{"running", true, []string{"running"}, verdictWait, -1},
		{"retrying", false, []string{"retrying"}, verdictWait, -1},
		{"waiting for a usage limit", false, []string{"waiting_for_budget"}, verdictWait, -1},
		{"join: failed and done", false, []string{"failed", "done"}, verdictRun, -1},
		{"join: failed and done, requires success", true, []string{"done", "failed"}, verdictSkip, 1},
		{"join: all failed", false, []string{"failed", "failed"}, verdictRun, -1},
		{"join: all failed, requires success", true, []string{"failed", "failed"}, verdictSkip, 0},
		{"join: failed and canceled", false, []string{"failed", "canceled"}, verdictSkip, 1},
		{"join: failed and canceled, requires success", true, []string{"failed", "canceled"}, verdictSkip, 0},
		{"join: a skip beside a running step", false, []string{"running", "canceled"}, verdictSkip, 1},
		{"join: a failure beside a running step", false, []string{"failed", "running"}, verdictWait, -1},
		{"join: a failure beside a running step, requires success", true, []string{"running", "failed"}, verdictSkip, 1},
		{"join: done and running", true, []string{"done", "running"}, verdictWait, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, at := afterParents(tc.requires, tc.ends)
			if got != tc.want || at != tc.at {
				t.Fatalf("afterParents(%t, %v) = %d at %d, want %d at %d", tc.requires, tc.ends, got, at, tc.want, tc.at)
			}
		})
	}
}

func TestSkipReason(t *testing.T) {
	for end, want := range map[string][3]string{
		"failed":   {"parent_failed", "Skipped: the previous step failed", "failed"},
		"canceled": {"parent_canceled", "Skipped: the previous step was canceled", "was canceled"},
		"skipped":  {"parent_skipped", "Skipped: the previous step was skipped", "was skipped"},
	} {
		code, note := skipReason(end)
		if code != want[0] || note != want[1] || skipVerb(end) != want[2] {
			t.Fatalf("skipReason(%q) = %q, %q, %q; want %v", end, code, note, skipVerb(end), want)
		}
	}
}
