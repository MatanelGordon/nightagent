package main

import (
	"context"
	"slices"
	"testing"
	"time"
)

// A file that is gone is no row here: the caller is done before it asks.
func TestClaimEndTable(t *testing.T) {
	read := func(digest string, rested bool) claimText { return claimText{digest: digest, rested: rested} }
	unsettled, unreadable := claimText{state: claimUnsettled}, claimText{state: claimUnreadable}
	for _, test := range []struct {
		name  string
		texts []string
		now   claimText
		want  claimEnd
	}{
		{"no run, rested", nil, read("a", true), claimBack},
		{"no run, not rested", nil, read("a", false), claimBack},
		{"no run, changing", nil, unsettled, claimBack},
		{"no run, unreadable", nil, unreadable, claimBack},
		{"changing", []string{"a"}, unsettled, claimStays},
		{"changing, with the digest of the run", []string{"a"}, claimText{digest: "a", state: claimUnsettled, rested: true}, claimStays},
		{"changing, no digest recorded", []string{""}, unsettled, claimStays},
		{"unreadable", []string{"a"}, unreadable, claimAside},
		{"unreadable, with the digest of the run", []string{"a"}, claimText{digest: "a", state: claimUnreadable, rested: true}, claimAside},
		{"unreadable, no digest recorded", []string{""}, unreadable, claimAside},
		{"same text, rested", []string{"a"}, read("a", true), claimDelete},
		{"same text, not rested", []string{"a"}, read("a", false), claimStays},
		{"second text, rested", []string{"a", "b"}, read("b", true), claimDelete},
		{"same text beside an unrecorded one, rested", []string{"", "a"}, read("a", true), claimDelete},
		{"same text beside an unrecorded one, not rested", []string{"", "a"}, read("a", false), claimStays},
		{"another text, rested", []string{"a", "b"}, read("c", true), claimBack},
		{"another text, not rested", []string{"a", "b"}, read("c", false), claimBack},
		{"another text beside an unrecorded one, rested", []string{"a", ""}, read("c", true), claimAside},
		{"another text beside an unrecorded one, not rested", []string{"a", ""}, read("c", false), claimAside},
		{"no digest on either side", []string{""}, read("", true), claimAside},
		{"no digest now", []string{"a"}, read("", true), claimBack},
	} {
		if got := claimEndOf(test.texts, test.now); got != test.want {
			t.Errorf("%s: claimEndOf = %d, want %d", test.name, got, test.want)
		}
	}
}

func TestClaimEndOfStart(t *testing.T) {
	start := sourceStart{
		Committed: map[string]bool{"night": true},
		Took:      map[string]map[string]bool{"night": {"1a-x.md": true, "1b-y.md": true, "1c-z.md": true}},
		Texts: map[string]map[string][]string{
			"night": {"1a-x.md": {"a", "b"}, "1b-y.md": {""}, "1d-not-taken.md": {"a"}},
			"lost":  {"1a-x.md": {"a"}},
		},
	}
	now := claimText{digest: "a", rested: true}
	for _, test := range []struct {
		token, name string
		texts       []string
		end         claimEnd
	}{
		{"night", "1a-x.md", []string{"a", "b"}, claimDelete},
		{"night", "1b-y.md", []string{""}, claimAside},
		{"night", "1c-z.md", []string{""}, claimAside}, // it ran, and nothing says with which text
		{"night", "1d-not-taken.md", nil, claimBack},
		{"lost", "1a-x.md", nil, claimBack},
	} {
		if got := start.textsOf(test.token, test.name); !slices.Equal(got, test.texts) {
			t.Errorf("textsOf(%s, %s) = %q, want %q", test.token, test.name, got, test.texts)
		}
		if got := start.claimEnd(test.token, test.name, now); got != test.end {
			t.Errorf("claimEnd(%s, %s) = %d, want %d", test.token, test.name, got, test.end)
		}
	}

	// A caller from before Took: every claim of a committed token ran.
	old := sourceStart{Committed: map[string]bool{"night": true}}
	if got := old.claimEnd("night", "1a-x.md", now); got != claimDelete {
		t.Errorf("without Took, a committed token = %d, want %d", got, claimDelete)
	}
	if got := old.claimEnd("lost", "1a-x.md", now); got != claimBack {
		t.Errorf("without Took, another token = %d, want %d", got, claimBack)
	}
}

// startRecorder keeps the start that the engine gives to Begin.
type startRecorder struct {
	*memorySource
	start sourceStart
}

func (r *startRecorder) Begin(ctx context.Context, start sourceStart) (sourceLease, error) {
	r.start = start
	return r.memorySource.Begin(ctx, start)
}

func TestClaimEndStartHasSaved(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src := &startRecorder{memorySource: namedMemorySource("drop", time.Second)}
	e := withSources(t, s, src)
	first := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	latest := first.Add(time.Hour)
	steps := func(source string) []*step { return []*step{{Name: "1a-x.md", Source: source, SourceDigest: "a"}} }

	e.mu.Lock()
	defer e.mu.Unlock()
	e.runs = []*run{
		{Token: "twice", Started: first, Steps: steps("drop")},
		{Token: "twice", Started: latest, Steps: steps("drop")},
		{Token: "once", Started: first, Steps: steps("drop")},
		{Token: "elsewhere", Started: first, Steps: steps("other")},
		{Started: latest, Steps: steps("drop")}, // no token: it took nothing from a source
	}
	_, err := e.collectStart("manual", false, true)
	must(t, err)
	saved := src.start.Saved
	if len(saved) != 2 || !saved["twice"].Equal(latest) || !saved["once"].Equal(first) {
		t.Fatalf("Saved = %v, want twice at %v and once at %v", saved, latest, first)
	}
}
