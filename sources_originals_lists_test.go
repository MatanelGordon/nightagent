package main

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// What says beforehand what a start takes knows the originals that a run left in
// their source as well: a start removes them and does not run them.

// leftInInbox is a NightAgent whose run had the text of 1a-x.md from the chain,
// while the original had to stay in the inbox.
func leftInInbox(t *testing.T) (e *engine, write, inbox string) {
	t.Helper()
	e, _, write = mcpTestEngine(t, nil)
	inbox = e.s.folder("inbox")
	prompts(t, e.s, map[string]string{"1a-x.md": "the text", "1b-q.md": ""})
	ageFile(t, filepath.Join(inbox, "1a-x.md"), time.Hour)
	queueCopyOf(t, e, "", "1a-x.md")
	originalsStart(t, e, "the text")
	must(t, os.Remove(filepath.Join(inbox, "1b-q.md")))
	if marks := originalsMarks(t, e); marks != 1 {
		t.Fatalf("the run has %d marks, want 1", marks)
	}
	return e, write, inbox
}

// waitingOf is this file in the list of the waiting prompts of a source.
func waitingOf(t *testing.T, e *engine, source, name string) waitingFile {
	t.Helper()
	items, err := e.waitingFiles(t.Context(), source)
	must(t, err)
	at := slices.IndexFunc(items, func(item waitingFile) bool { return item.Name == name })
	if at < 0 {
		t.Fatalf("%s is not in the list %+v", name, items)
	}
	return items[at]
}

// The plan names what the start collects, so the start is not refused.
func TestSourceOriginalsListsMCPStart(t *testing.T) {
	e, write, inbox := leftInInbox(t)
	if text, failed := callTool(t, e, write, "night_plan", map[string]any{"action": "start"}); !failed || !strings.Contains(text, "nothing_scheduled") {
		t.Errorf("the plan with nothing else = %s", text)
	}
	prompts(t, e.s, map[string]string{"1b-new.md": "new"})
	plan := planned(t, e, write, map[string]any{"action": "start"})
	if would := string(encodeJSON(plan["would"], false)); !strings.Contains(would, "1b-new.md") || strings.Contains(would, "1a-x.md") {
		t.Errorf("the plan says %s", would)
	}
	if steps := encodeJSON(confirmed(t, e, write, plan)["steps"], false); strings.TrimSpace(string(steps)) != `["1b-new.md"]` {
		t.Errorf("the run has %s", steps)
	}
	if names := inboxNames(t, inbox); slices.Contains(names, "1a-x.md") {
		t.Errorf("the inbox has %q", names)
	}
}

func TestSourceOriginalsListsWaitingFiles(t *testing.T) {
	e, _, inbox := leftInInbox(t)
	prompts(t, e.s, map[string]string{"1b-new.md": "new"})
	// A start does not copy the files of an original, so what is wrong with them
	// keeps nothing else from running.
	files := filepath.Join(inbox, "1a-x.files")
	must(t, os.Mkdir(files, 0750))
	must(t, os.Symlink("nowhere", filepath.Join(files, "link")))
	if item := waitingOf(t, e, "", "1a-x.md"); item.Runs || item.Queued || item.Blocked || item.FilesIssue == "" {
		t.Errorf("the original is listed as %+v", item)
	}
	if item := waitingOf(t, e, "", "1b-new.md"); !item.Runs {
		t.Errorf("the new prompt is listed as %+v", item)
	}
	must(t, os.RemoveAll(files))
	// A person can still add it to the chain.
	queueCopyOf(t, e, "", "1a-x.md")
	if item := waitingOf(t, e, "", "1a-x.md"); item.Runs || !item.Queued {
		t.Errorf("the original with a new copy is listed as %+v", item)
	}
}

// The same text with a newer time is a new prompt, in every list.
func TestSourceOriginalsListsNewUpload(t *testing.T) {
	e, _, inbox := leftInInbox(t)
	ageFile(t, filepath.Join(inbox, "1a-x.md"), -time.Minute)
	if item := waitingOf(t, e, "", "1a-x.md"); !item.Runs {
		t.Errorf("the new upload is listed as %+v", item)
	}
	if view := e.queueView(e.s, cloneQueue(e.queue)); view.ByName["runs"] != 1 {
		t.Errorf("by name: %v", view.ByName)
	}
	added, _, err := e.queueImport(t.Context(), "", "import", false, time.Now())
	if err != nil || len(added) != 1 || added[0].File != "1a-x.md" {
		t.Errorf("the import added %+v, %v", added, err)
	}
}

func TestSourceOriginalsListsCountByName(t *testing.T) {
	e, _, _ := leftInInbox(t)
	count := func(runs int, starts bool) {
		t.Helper()
		if view := e.queueView(e.s, cloneQueue(e.queue)); view.ByName["runs"] != runs {
			t.Errorf("by name: %v, want %d that run", view.ByName, runs)
		}
		if scheduled := e.scheduledByName(t.Context(), e.s); scheduled != starts {
			t.Errorf("a start by name is made: %v, want %v", scheduled, starts)
		}
	}
	count(0, true) // Only a start takes the original away, or sees that its files are new.
	prompts(t, e.s, map[string]string{"1b-new.md": "new"})
	count(1, true)
	originalsStart(t, e, "new")
	count(0, false)
}

// All waiting prompts are imported, and the text that ran is not one of them.
func TestSourceOriginalsListsImport(t *testing.T) {
	for _, from := range []string{"import", "upgrade"} {
		t.Run(from, func(t *testing.T) {
			e, _, _ := leftInInbox(t)
			prompts(t, e.s, map[string]string{"2a-next.md": "next"})
			added, left, err := e.queueImport(t.Context(), "", from, false, time.Now())
			if err != nil || len(left) != 0 || len(added) != 1 || added[0].File != "2a-next.md" || len(added[0].After) != 0 {
				t.Errorf("the import added %+v and left %q, %v", added, left, err)
			}
		})
	}
}

// A remote source tells the time of a file only when it is read.
func TestSourceOriginalsListsRemote(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text")
	e, _ := sftpWritingEngine(t, server)
	server.leaveOriginal(t, e, 0)
	server.put(t, "2a-next.md", "next")
	if item := waitingOf(t, e, "drop", "1a-x.md"); item.Runs || item.Queued {
		t.Errorf("the original is listed as %+v", item)
	}
	if item := waitingOf(t, e, "drop", "2a-next.md"); !item.Runs {
		t.Errorf("the new prompt is listed as %+v", item)
	}
	if answer := send(e, http.MethodPost, "/api/queue/import", `{"source":"drop"}`, nil); answer.Code != http.StatusOK {
		t.Fatalf("the import answered %d %s", answer.Code, answer.Body)
	}
	if len(e.queue.Entries) != 1 || e.queue.Entries[0].File != "2a-next.md" {
		t.Errorf("the chain has %+v", e.queue.Entries)
	}
	originalsStart(t, e, "next")
	server.wantFiles(t)
}
