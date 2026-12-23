package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestHistorySettings tries history.keep_days at its limits. A refused value is
// named first in the message, because the Settings page opens its tab by it.
func TestHistorySettings(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	load := func(text string) (*settings, error) {
		write(t, file, text)
		return loadSettings(file)
	}
	s, err := load("")
	must(t, err)
	if got := s.integer("history", "keep_days"); got != 7 {
		t.Errorf("history.keep_days is %d by default, want 7", got)
	}
	for _, c := range []struct {
		value int
		good  bool
	}{{0, true}, {1, true}, {3650, true}, {-1, false}, {3651, false}} {
		s, err := load(fmt.Sprintf("history:\n  keep_days: %d\n", c.value))
		if c.good && (err != nil || s.integer("history", "keep_days") != c.value) {
			t.Errorf("history.keep_days: %d was refused: %v", c.value, err)
		}
		if !c.good && (err == nil || err.Error() != "history.keep_days must be from 0 to 3650") {
			t.Errorf("history.keep_days: %d gave %v", c.value, err)
		}
	}
	if _, err := load("history:\n  keep_months: 1\n"); err == nil || !strings.Contains(err.Error(), "history.keep_months") {
		t.Errorf("an unknown setting gave %v", err)
	}
	example, err := os.ReadFile("nightagent.example.yaml")
	must(t, err)
	if s, err := load(string(example)); err != nil || s.integer("history", "keep_days") != 7 {
		t.Errorf("the example configuration gives %v", err)
	}
	t.Setenv("NIGHTAGENT_HISTORY_KEEP_DAYS", "0")
	if s, err := load(""); err != nil || s.integer("history", "keep_days") != 0 || s.env["history.keep_days"] != "NIGHTAGENT_HISTORY_KEEP_DAYS" {
		t.Errorf("the environment did not set history.keep_days: %v", err)
	}
	t.Setenv("NIGHTAGENT_HISTORY_KEEP_DAYS", "4000")
	if _, err := load(""); err == nil || !strings.HasPrefix(err.Error(), "history.keep_days ") {
		t.Errorf("4000 days from the environment gave %v", err)
	}
}

// release020Run is run.json as release 0.2.0 reads it.
type release020Run struct {
	ID       string    `json:"id"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Stop     time.Time `json:"stop"`
	Cutoff   time.Time `json:"cutoff"`
	Paused   bool      `json:"paused"`
	Steps    []struct {
		Name     string          `json:"name"`
		Chain    string          `json:"chain"`
		Slug     string          `json:"slug"`
		Status   string          `json:"status"`
		Attempts int             `json:"attempts"`
		Options  json.RawMessage `json:"options"`
		Digest   string          `json:"digest,omitempty"`
	} `json:"steps"`
	Origin *origin `json:"origin,omitempty"`
}

// TestHistoryRecord: a run records what started it, and each step its source,
// its file there and the step it runs again. run.json of 0.2.0 still loads,
// and 0.2.0 still reads the new one.
func TestHistoryRecord(t *testing.T) {
	t.Run("new runs", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		again := &rerunOf{Run: "2026-12-18_1700", Step: "02a-refactor.md", Edited: true}
		items := []prompt{
			historyInboxPrompt(s, "1a-plain.md", "Plain"),
			{Name: "1b-shared.md", Chain: "b", Order: 1, Slug: "shared", Raw: []byte("Shared"), Source: "lab", File: "1b-from-lab.md"},
			{Name: "02a-refactor.md", Chain: "c", Order: 1, Slug: "refactor", Raw: []byte("Again\r\n"), RerunOf: again},
		}
		e.mu.Lock()
		r, err := e.createRun(time.Now(), items, nil, nil, "rerun")
		e.mu.Unlock()
		must(t, err)
		b, err := os.ReadFile(e.statePath(r.ID))
		must(t, err)
		var saved run
		must(t, json.Unmarshal(b, &saved))
		plain, shared, rerun := saved.getStep("1a-plain.md"), saved.getStep("1b-shared.md"), saved.getStep("02a-refactor.md")
		if saved.Trigger != "rerun" || saved.Archive != nil {
			t.Errorf("the run says trigger %q and archive %+v", saved.Trigger, saved.Archive)
		}
		if plain.Source != "" || plain.File != "" || plain.RerunOf != nil || plain.Digest != "" || plain.sourceFile() != "1a-plain.md" {
			t.Errorf("a prompt of the inbox: %+v", plain)
		}
		if shared.Source != "lab" || shared.File != "1b-from-lab.md" || shared.sourceFile() != "1b-from-lab.md" {
			t.Errorf("a prompt of another source: %+v", shared)
		}
		if rerun.RerunOf == nil || *rerun.RerunOf != *again || rerun.Digest != digest([]byte("Again\r\n")) {
			t.Errorf("a prompt run again: %+v", rerun)
		}
		for _, absent := range []string{`"source": ""`, `"file": ""`, `"rerun_of": null`, `"archive"`} {
			if bytes.Contains(b, []byte(absent)) {
				t.Errorf("run.json has %s:\n%s", absent, b)
			}
		}
		for _, by := range []string{"manual", "schedule"} {
			locked(e, r.ID, func(r *run) { r.Finished = time.Now() })
			prompts(t, s, map[string]string{"1a-next.md": "Next"})
			started, err := triggered(e, by)
			must(t, err)
			if b, _ := os.ReadFile(e.statePath(started.ID)); !bytes.Contains(b, []byte(`"trigger": "`+by+`"`)) || started.Steps[0].Digest != "" {
				t.Errorf("a %s run is saved as:\n%s", by, b)
			}
			r = started
		}
	})
	t.Run("old runs", func(t *testing.T) {
		s := quietSettings(t, nil)
		id := "2026-12-01_1700"
		must(t, os.MkdirAll(filepath.Join(s.folder("results"), id, ".state"), 0750))
		must(t, os.MkdirAll(filepath.Join(s.folder("archive"), id), 0700))
		write(t, filepath.Join(s.folder("archive"), id, "1a-old.md"), "# Old work\nDo it")
		write(t, filepath.Join(s.folder("results"), id, ".state", "run.json"), `{"id":"`+id+`","started":"2026-12-01T15:00:00Z","finished":"2026-12-01T16:00:00Z",
			"stop":"0001-01-01T00:00:00Z","cutoff":"0001-01-01T00:00:00Z","paused":false,
			"steps":[{"name":"1a-old.md","chain":"a","slug":"old","status":"done","attempts":1,"failures":0,"waits":0,
			"started":"2026-12-01T15:00:00Z","finished":"2026-12-01T16:00:00Z","next":"0001-01-01T00:00:00Z","events":[],
			"report_next":"0001-01-01T00:00:00Z","report_at":"0001-01-01T00:00:00Z","options":{}}]}`)
		e := idleEngine(t, s)
		locked(e, id, func(r *run) {
			if r == nil || r.Trigger != "" || r.Archive != nil || r.Steps[0].Source != "" || r.Steps[0].RerunOf != nil {
				t.Fatalf("the old run loads as %+v", r)
			}
		})
		response, list := historyCall(t, e, "GET", "/api/history", "")
		items, _ := list["items"].([]any)
		if response.Code != 200 || len(items) != 1 {
			t.Fatalf("history of the old run: %d %s", response.Code, response.Body)
		}
		entry := items[0].(map[string]any)
		if entry["trigger"] != "" || entry["prompt"] != "kept" || entry["title"] != "Old work" || entry["source"] != "" {
			t.Errorf("the old run is listed as %v", entry)
		}
	})
	t.Run("old reader", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		id := finishedHistoryRun(t, e, time.Now(), "rerun", prompt{Name: "1a-again.md", Chain: "a", Order: 1, Slug: "again", Raw: []byte("Again"), Source: "lab", File: "1a-x.md", RerunOf: &rerunOf{Run: "r", Step: "1a-again.md"}})
		locked(e, id, func(r *run) {
			r.Archive = &outputState{State: "removed", At: time.Now().UTC(), KeepDays: 7}
			must(t, e.persist(r))
		})
		b, err := os.ReadFile(e.statePath(id))
		must(t, err)
		for _, field := range []string{`"trigger"`, `"archive"`, `"source"`, `"file"`, `"rerun_of"`, `"digest"`} {
			if !bytes.Contains(b, []byte(field)) {
				t.Errorf("run.json lacks %s:\n%s", field, b)
			}
		}
		var old release020Run
		if err = json.Unmarshal(b, &old); err != nil || old.ID != id || len(old.Steps) != 1 || old.Steps[0].Name != "1a-again.md" || old.Steps[0].Status != "done" || old.Finished.IsZero() {
			t.Fatalf("0.2.0 reads %+v: %v\n%s", old, err, b)
		}
	})
}

// historyArchiveCase makes the bytes of one prompt that can run: maybe a BOM,
// CRLF or LF, maybe front matter, then a line of text and random bytes, NUL
// and broken UTF-8 among them.
func historyArchiveCase(seed int64) []byte {
	rng := rand.New(rand.NewSource(seed))
	newline := []string{"\n", "\r\n"}[rng.Intn(2)]
	var b []byte
	switch rng.Intn(3) {
	case 0:
		b = append(b, "\uFEFF"...)
	case 1:
		b = append(b, "---"+newline+"model: m"+fmt.Sprint(seed)+newline+"---"+newline...)
	}
	b = append(b, fmt.Sprintf("Work on case %d", seed)+newline...)
	for i := rng.Intn(40); i > 0; i-- {
		switch rng.Intn(7) {
		case 0:
			b = append(b, byte(rng.Intn(256)))
		case 1:
			b = append(b, "   "...)
		case 2:
			b = append(b, newline...)
		case 3:
			b = append(b, 0)
		case 4:
			b = append(b, 0xC3) // The first byte of a two-byte rune, alone.
		case 5:
			b = append(b, '\r')
		default:
			b = append(b, "text ü 🌙 "...)
		}
	}
	return b
}

// TestHistoryArchiveExact: 200 seeded prompts with CRLF, a BOM, trailing
// spaces, front matter, NUL and invalid UTF-8 reach the archive byte for byte
// through the snapshot, and the history API gives the same bytes back.
func TestHistoryArchiveExact(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	const rounds, chains = 25, "abcdefgh"
	for round := 0; round < rounds; round++ {
		want := map[string][]byte{}
		for i, chain := range chains {
			name := fmt.Sprintf("1%c-case.md", chain)
			want[name] = historyArchiveCase(int64(round*len(chains) + i))
			must(t, os.WriteFile(filepath.Join(s.folder("inbox"), name), want[name], 0600))
		}
		r, err := triggered(e, "manual")
		must(t, err)
		for name, original := range want {
			if got := archiveBytes(t, s, r.ID, name); !bytes.Equal(got, original) {
				t.Fatalf("round %d: the copy of %s is %q, want %q", round, name, got, original)
			}
			response := send(e, "GET", "/api/history/"+r.ID+"/"+name+"/raw", "", nil)
			if response.Code != 200 || !bytes.Equal(response.Body.Bytes(), original) {
				t.Fatalf("round %d: raw of %s answered %d with %q, want %q", round, name, response.Code, response.Body, original)
			}
			_, detail := historyCall(t, e, "GET", "/api/history/"+r.ID+"/"+name, "")
			content, isText := detail["content"].(string)
			if detail["digest"] != digest(original) || detail["utf8"] != utf8.Valid(original) || isText != utf8.Valid(original) || isText && content != string(original) {
				t.Fatalf("round %d: %s reads as %v", round, name, detail)
			}
		}
		if left, err := os.ReadDir(s.folder("inbox")); err != nil || len(left) != 0 {
			t.Fatalf("round %d: the inbox still has %v (%v)", round, left, err)
		}
		locked(e, r.ID, func(r *run) { r.Finished = time.Now() })
	}
}

// TestHistoryNightWaitsBehindRerun: the nightly snapshot is taken on time
// while a rerun works, and waits behind it. Run now still refuses, and a
// manual run still refuses the night.
func TestHistoryNightWaitsBehindRerun(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	e.mu.Lock()
	rerun, err := e.createRun(time.Now().Add(-time.Minute), []prompt{{Name: "1a-again.md", Chain: "a", Order: 1, Slug: "again", Raw: []byte("Again"), RerunOf: &rerunOf{Run: "2026-12-18_1700", Step: "1a-again.md"}}}, nil, nil, "rerun")
	e.mu.Unlock()
	must(t, err)
	prompts(t, s, map[string]string{"1a-night.md": "Night"})
	if _, err := triggered(e, "manual"); err == nil {
		t.Fatal("Run now started beside an unfinished rerun")
	}
	night, err := triggered(e, "schedule")
	if err != nil {
		t.Fatalf("the nightly snapshot waited for a rerun: %v", err)
	}
	e.mu.Lock()
	owner, inbox := e.slotOwner(), e.unfinishedInbox()
	e.mu.Unlock()
	if owner != rerun || inbox != night {
		t.Errorf("the slot belongs to %v and the inbox run is %v, want the rerun %s and the night %s", owner, inbox, rerun.ID, night.ID)
	}

	// A manual run still refuses the night, as before.
	s = quietSettings(t, nil)
	e = idleEngine(t, s)
	prompts(t, s, map[string]string{"1a-manual.md": "Manual"})
	_, err = triggered(e, "manual")
	must(t, err)
	prompts(t, s, map[string]string{"1a-night.md": "Night"})
	if _, err := triggered(e, "schedule"); err == nil {
		t.Error("the night started beside an unfinished manual run")
	}
}

// TestHistoryRetryInPlace: Retry and Rerun inside a run refuse a run whose
// copies were removed, and a step whose copy is missing, because every attempt
// reads it. With its copies they work as before.
func TestHistoryRetryInPlace(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	ended := time.Now().Add(-time.Hour).Truncate(time.Second)
	removed := finishedHistoryRun(t, e, ended, "manual", historyInboxPrompt(s, "1a-removed.md", "Removed"))
	missing := finishedHistoryRun(t, e, ended, "manual", historyInboxPrompt(s, "1a-missing.md", "Missing"))
	kept := finishedHistoryRun(t, e, ended, "manual", historyInboxPrompt(s, "1a-kept.md", "Kept"), historyInboxPrompt(s, "2a-later.md", "Later"))
	locked(e, removed, func(r *run) { r.Archive = &outputState{State: "removed", At: time.Now().UTC(), KeepDays: 7} })
	must(t, os.Remove(archivedPath(s, missing, "1a-missing.md")))
	must(t, os.Remove(archivedPath(s, kept, "2a-later.md")))
	for _, c := range []struct{ path, want string }{
		{"/api/runs/" + removed + "/1a-removed.md/retry", "the prompts of run " + removed + " were removed 7 days after it ended (history.keep_days), so it cannot run again"},
		{"/api/runs/" + removed + "/1a-removed.md/rerun", "were removed 7 days after it ended"},
		{"/api/runs/" + missing + "/1a-missing.md/retry", "the copy of 1a-missing.md is missing from the archive, so it cannot run again"},
		{"/api/runs/" + kept + "/1a-kept.md/rerun", "the copy of 2a-later.md is missing from the archive"},
	} {
		response := send(e, "POST", c.path, "{}", nil)
		if response.Code != 409 || !strings.Contains(response.Body.String(), c.want) {
			t.Errorf("%s answered %d %s, want 409 with %q", c.path, response.Code, response.Body, c.want)
		}
	}
	locked(e, kept, func(r *run) {
		if !r.Finished.Equal(ended) || r.getStep("1a-kept.md").Status != "done" {
			t.Errorf("a refused rerun changed the run: %+v", r)
		}
	})
	if response := send(e, "POST", "/api/runs/"+kept+"/1a-kept.md/retry", "{}", nil); response.Code != 200 {
		t.Fatalf("a retry with its copy answered %d %s", response.Code, response.Body)
	}
	locked(e, kept, func(r *run) {
		if !r.Finished.IsZero() || r.getStep("1a-kept.md").Status != "queued" {
			t.Errorf("the retry did not reopen the run: %+v", r)
		}
	})
}
