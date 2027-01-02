package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A prompt that only looks like the original that a run left behind is a new one.
// It runs, and nothing is deleted whose text no run has.

// putAt is put with the time of the file.
func (s *sftpClaimServer) putAt(t *testing.T, name, text string, changed time.Time) {
	t.Helper()
	s.put(t, name, text)
	s.showTime("/prompts/"+name, changed)
}

// The name is the same, and the text, the time or what happened meanwhile says
// that the file is not the original.
func TestSourceOriginalsNewPromptRuns(t *testing.T) {
	const ago = 30 * time.Minute // when the run of the copy began
	nothing := func(t *testing.T, e *engine) { originalsNothing(t, e) }
	for what, test := range map[string]struct {
		before func(t *testing.T, server *sftpClaimServer, e *engine)
		text   string
		age    time.Duration
	}{
		"uploaded again after the run":   {text: "the text", age: ago - 10*time.Minute},
		"uploaded in the same second":    {text: "the text", age: ago},
		"another text with the old time": {text: "another text", age: time.Hour},
		"another text with a new time":   {text: "another text", age: time.Minute},
		"put back after NightAgent removed it": {text: "the text", age: time.Hour, before: func(t *testing.T, server *sftpClaimServer, e *engine) {
			nothing(t, e)
			server.wantFiles(t)
		}},
		"put back after it was seen to be gone": {text: "the text", age: time.Hour, before: func(t *testing.T, server *sftpClaimServer, e *engine) {
			server.remove(t, "1a-x.md")
			nothing(t, e)
		}},
		"put back after another text ran": {text: "the text", age: time.Hour, before: func(t *testing.T, server *sftpClaimServer, e *engine) {
			server.put(t, "1a-x.md", "another text")
			originalsStart(t, e, "another text")
		}},
		"put back after a new upload ran": {text: "the text", age: time.Hour, before: func(t *testing.T, server *sftpClaimServer, e *engine) {
			server.putAt(t, "1a-x.md", "the text", time.Now().Add(-time.Minute))
			originalsStart(t, e, "the text")
		}},
	} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-x.md", "the text")
			e, _ := sftpWritingEngine(t, server)
			server.leaveOriginal(t, e, ago)
			if test.before != nil {
				test.before(t, server, e)
			}
			server.putAt(t, "1a-x.md", test.text, time.Now().Add(-test.age))
			originalsStart(t, e, test.text)
			server.wantFiles(t)
			originalsNothing(t, e)
		})
	}
}

// Without a usable time nobody can say whether the file is the original, so it runs.
func TestSourceOriginalsNewWithoutATimeRuns(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text")
	e, _ := sftpWritingEngine(t, server)
	server.leaveOriginal(t, e, 0)
	server.showTime("/prompts/1a-x.md", time.Unix(0, 0))
	originalsStart(t, e, "the text")
}

// A source that keeps its files has no original that is left: the prompt stays
// there in any case, and every start by hand takes it by its name.
func TestSourceOriginalsNewSourceThatKeepsItsFiles(t *testing.T) {
	for what, change := range map[string]func(*sourceConfig){
		"snapshot keep": func(config *sourceConfig) { config.Snapshot = "keep" },
		"read only":     func(config *sourceConfig) { config.ReadOnly = true },
	} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-x.md", "the text")
			src := server.source(t, func(config *sourceConfig) {
				config.ScheduleByName, config.Timeout = true, 10*time.Second
				change(config)
			})
			s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
			src.settings = s
			e := withSources(t, s, src)
			sftpQueueCopy(t, e, "1a-x.md")
			server.unlisted()
			originalsStart(t, e, "the text")
			if marks := originalsMarks(t, e); marks != 0 {
				t.Fatalf("the run has %d marks", marks)
			}
			server.onLook(nil)
			originalsStart(t, e, "the text")
			server.wantFiles(t, "/prompts/1a-x.md=the text")
		})
	}
}

// An upload may still have a young original open, so it is left alone until it has
// rested. Its text ran, so it does not run meanwhile, and its chain goes on.
func TestSourceOriginalsNewlyWrittenWaits(t *testing.T) {
	restFor(t, 10*time.Minute)
	server := startSFTPClaimServer(t)
	server.putAt(t, "1a-x.md", "the text", time.Now().Add(-5*time.Minute))
	e, _ := sftpWritingEngine(t, server)
	server.leaveOriginal(t, e, 0)
	originalsNothing(t, e)
	server.wantFiles(t, "/prompts/1a-x.md=the text")
	if marks := originalsMarks(t, e); marks != 1 {
		t.Fatalf("the runs have %d marks, want the one of the original that stays", marks)
	}
	server.put(t, "2a-next.md", "next")
	originalsStart(t, e, "next")
	server.showTime("/prompts/1a-x.md", time.Now().Add(-12*time.Minute)) // Time goes by.
	originalsNothing(t, e)
	server.wantFiles(t)
}

// Its text is not known while it changes, so the mark of a run says nothing.
func TestSourceOriginalsNewTextWhileItIsRead(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text")
	e, start := sftpWritingEngine(t, server)
	server.leaveOriginal(t, e, 0)
	server.writing("1a-x.md")
	if _, err := start(); !errors.Is(err, errSFTPBeingWritten) {
		t.Fatalf("the start = %v", err)
	}
	server.onLook(nil)
	server.put(t, "1a-x.md", "the text")
	originalsNothing(t, e)
	server.wantFiles(t)
}

// When a mark cannot be removed from run.json, the next start tries again.
func TestSourceOriginalsNewAfterAFailedSave(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text")
	e, _ := sftpWritingEngine(t, server)
	server.leaveOriginal(t, e, 0)
	server.remove(t, "1a-x.md")
	folder := filepath.Dir(e.statePath(e.runs[0].ID))
	must(t, os.Chmod(folder, 0500))
	t.Cleanup(func() { _ = os.Chmod(folder, 0750) })
	originalsNothing(t, e)
	if marks := originalsMarks(t, e); marks != 1 || e.fault != nil {
		t.Fatalf("%d marks are saved, and the service has the fault %v", marks, e.fault)
	}
	must(t, os.Chmod(folder, 0750))
	originalsNothing(t, e)
	if marks := originalsMarks(t, e); marks != 0 {
		t.Fatalf("%d marks are saved after the second start", marks)
	}
	server.put(t, "1a-x.md", "the text")
	originalsStart(t, e, "the text")
	server.wantFiles(t)
}

// Files that somebody puts beside an original later are of no run.
func TestSourceOriginalsNewFilesStay(t *testing.T) {
	root, inbox := sharedInbox(t, map[string]string{"1a-x.md": "the text", "1b-q.md": ""})
	e, _ := folderClaimEngine(t, root)
	ageFile(t, filepath.Join(inbox, "1a-x.md"), time.Hour)
	queueCopyOf(t, e, "shared", "1a-x.md")
	originalsStart(t, e, "the text")
	must(t, os.Remove(filepath.Join(inbox, "1b-q.md")))
	files := filepath.Join(inbox, "1a-x.files")
	must(t, os.Mkdir(files, 0750))
	write(t, filepath.Join(files, "data.txt"), "data")
	for range 2 {
		originalsNothing(t, e)
		if text := fileText(t, filepath.Join(files, "data.txt")); text != "data" {
			t.Fatalf("the file has %q", text)
		}
	}
	must(t, os.RemoveAll(files))
	originalsNothing(t, e)
	if names := inboxNames(t, inbox); len(names) != 0 {
		t.Fatalf("the inbox has %q", names)
	}
}
