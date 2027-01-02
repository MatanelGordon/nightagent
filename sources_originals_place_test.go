package main

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A mark is about one folder that gives its prompts away. These tests change the
// source after the run that left the original, or what the server says about it.

// changeSource saves another configuration of a source.
func changeSource(t *testing.T, e *engine, id string, change func(*sourceConfig)) {
	t.Helper()
	config := e.currentSources().byID[id].Config()
	fields := map[string]any{}
	for key, value := range config.Fields {
		fields[key] = value
	}
	config.Fields = fields
	change(&config)
	kind, ok := sourceKindNamed(config.Kind)
	if !ok {
		t.Fatalf("no kind %s", config.Kind)
	}
	src, err := kind.Open(config, sourceEnv{Settings: e.s, StateDir: filepath.Join(e.s.folder("results"), ".sources", id)})
	must(t, err)
	if remote, ok := src.(*sftpSource); ok {
		sftpTestEnds(t, remote)
	}
	e.sources.Store(replaceTestSource(e.currentSources(), src))
}

// oldInbox is a shared folder with the prompt 1a-x.md from an hour ago.
func oldInbox(t *testing.T) (root, inbox string) {
	t.Helper()
	root, inbox = sharedInbox(t, map[string]string{"1a-x.md": "the text"})
	ageFile(t, filepath.Join(inbox, "1a-x.md"), time.Hour)
	return root, inbox
}

// leaveInFolder makes a run of the copy of 1a-x.md while an invalid prompt beside
// it keeps the original in the folder.
func leaveInFolder(t *testing.T, e *engine, source, inbox string) {
	t.Helper()
	write(t, filepath.Join(inbox, "1b-q.md"), "")
	queueCopyOf(t, e, source, "1a-x.md")
	originalsStart(t, e, "the text")
	must(t, os.Remove(filepath.Join(inbox, "1b-q.md")))
	if marks := originalsMarks(t, e); marks != 1 {
		t.Fatalf("the run left %d marks", marks)
	}
}

func wantInbox(t *testing.T, inbox string, want ...string) {
	t.Helper()
	if names := inboxNames(t, inbox); !slices.Equal(names, want) {
		t.Fatalf("the inbox has %q, want %q", names, want)
	}
}

// The source shows another folder for a while. What is there is not the original,
// even with the same name, text and an older time, and what is not there says
// nothing about the original in the first folder.
func TestSourceOriginalsInAnotherFolder(t *testing.T) {
	for what, same := range map[string]bool{"with an equal prompt": true, "without it": false} {
		t.Run(what, func(t *testing.T) {
			root, inbox := oldInbox(t)
			e, _ := folderClaimEngine(t, root)
			leaveInFolder(t, e, "shared", inbox)
			other, otherInbox := oldInbox(t)
			if !same {
				must(t, os.Remove(filepath.Join(otherInbox, "1a-x.md")))
			}
			changeSource(t, e, "shared", func(config *sourceConfig) { config.Fields["path"] = other })
			if same {
				originalsStart(t, e, "the text")
			} else {
				originalsNothing(t, e)
			}
			wantInbox(t, otherInbox)
			wantInbox(t, inbox, "1a-x.md")
			changeSource(t, e, "shared", func(config *sourceConfig) { config.Fields["path"] = root })
			originalsNothing(t, e)
			wantInbox(t, inbox)
			if marks := originalsMarks(t, e); marks != 0 {
				t.Fatalf("%d marks stay", marks)
			}
		})
	}
}

// The same with a source that is removed, and added again with the same ID.
func TestSourceOriginalsOfARemovedSource(t *testing.T) {
	root, inbox := oldInbox(t)
	other, otherInbox := oldInbox(t)
	e := sourcesAPIEngine(t, "folders:\n  schedule_by_name: false\n")
	add := func(root string) {
		t.Helper()
		body := testSourceBody(t, e, `{"id":"lab","kind":"folder","schedule_by_name":true,"snapshot":"move","fields":{"path":"`+root+`","inbox":"inbox","outputs":""}}`)
		if status, _, _, raw := sourceRequest(t, e, http.MethodPost, "/api/sources", body, sourcesTag(t, e)); status >= 300 {
			t.Fatalf("the source was not added: %d %s", status, raw)
		}
	}
	remove := func() {
		t.Helper()
		if status, _, _, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", `{}`, sourcesTag(t, e)); status != http.StatusOK {
			t.Fatalf("the source was not removed: %d %s", status, raw)
		}
	}
	add(root)
	leaveInFolder(t, e, "lab", inbox)
	remove()
	add(other)
	originalsStart(t, e, "the text")
	wantInbox(t, otherInbox)
	wantInbox(t, inbox, "1a-x.md")
	remove()
	add(root)
	originalsNothing(t, e)
	wantInbox(t, inbox)
}

// While the source keeps its files, every start by hand runs them by their names.
// The mark waits for the day on which the source gives them away again.
func TestSourceOriginalsOfASourceThatKeepsForAWhile(t *testing.T) {
	for what, change := range map[string]func(*sourceConfig){
		"snapshot keep": func(config *sourceConfig) { config.Snapshot = "keep" },
		"snapshot copy": func(config *sourceConfig) { config.Snapshot = "copy" },
		"read only":     func(config *sourceConfig) { config.ReadOnly = true },
	} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-x.md", "the text")
			e, _ := sftpWritingEngine(t, server)
			before := e.currentSources().byID["drop"].Config()
			server.leaveOriginal(t, e, 0)
			changeSource(t, e, "drop", change)
			for range 2 {
				originalsStart(t, e, "the text")
			}
			server.wantFiles(t, "/prompts/1a-x.md=the text")
			if marks := originalsMarks(t, e); marks != 1 {
				t.Fatalf("%d marks, want the one of the first run", marks)
			}
			changeSource(t, e, "drop", func(config *sourceConfig) { *config = before })
			originalsNothing(t, e)
			server.wantFiles(t)
		})
	}
}

// The clock of the server is behind, so the original has rested by ours and not by
// the server's. No run has the text under the token of this start, so the file must
// not stay claimed: it goes back, and a later start takes it.
func TestSourceOriginalsNotRestedByTheServer(t *testing.T) {
	for what, other := range map[string]bool{"alone": false, "with another prompt": true} {
		t.Run(what, func(t *testing.T) {
			restFor(t, 10*time.Minute)
			server := startSFTPClaimServer(t)
			server.putAt(t, "1a-x.md", "the text", time.Now().Add(-15*time.Minute))
			e, _ := sftpWritingEngine(t, server)
			server.leaveOriginal(t, e, 0)
			server.hook(func(method, _, to string) error {
				if strings.HasSuffix(method, "Rename") && strings.HasSuffix(to, sftpRanMark) {
					return os.ErrPermission
				}
				return nil
			}, func(method, name, _ string) error {
				if method == "Mkdir" {
					server.setTime(name, time.Now().Add(-10*time.Minute))
				}
				return nil
			})
			log := captureEvents(t)
			if other {
				server.putAt(t, "1b-q.md", "q", time.Now().Add(-time.Hour))
				originalsStart(t, e, "q")
				if kept := keptReports(log); !strings.Contains(kept, "not_removed") {
					t.Fatalf("the report is %s", kept)
				}
			} else {
				originalsNothing(t, e)
				if kept := log.named("prompt.kept"); len(kept) != 1 || kept[0].Run != e.runs[0].ID || !is(kept[0], "why", "not_removed") {
					t.Fatalf("the reports are %+v, want one of the run that had the text", kept)
				}
			}
			if files := server.files(t, "/prompts"); !slices.Contains(files, "/prompts/1a-x.md=the text") {
				t.Fatalf("the original is not in the folder: %q", files)
			}
			if marks := originalsMarks(t, e); marks != 1 {
				t.Fatalf("%d marks, want the one of the original that stays", marks)
			}
			originalsNothing(t, e)
			server.hook(nil, nil)
			originalsNothing(t, e)
			for _, file := range server.files(t, "/prompts") {
				if !strings.HasPrefix(file, "/prompts/.nightagent/") || strings.Contains(file, "1a-x") {
					t.Fatalf("the server has %s", file)
				}
			}
			if marks := originalsMarks(t, e); marks != 0 {
				t.Fatalf("%d marks stay", marks)
			}
		})
	}
}

// Somebody uploads the same text again after the start read the original and before
// it claims it. That is a new prompt, as its time says.
func TestSourceOriginalsUploadedBeforeTheClaim(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text")
	e, start := sftpWritingEngine(t, server)
	server.leaveOriginal(t, e, 30*time.Minute)
	server.hook(func(method, from, _ string) error {
		if strings.HasSuffix(method, "Rename") && from == "/prompts/1a-x.md" {
			server.setTime(from, time.Now().Add(-15*time.Minute))
		}
		return nil
	}, nil)
	ran, err := start()
	server.hook(nil, nil)
	if !errors.Is(err, errSFTPBeingWritten) {
		t.Fatalf("the start ran %q, %v, want the new upload to be named", ran, err)
	}
	server.wantFiles(t, "/prompts/1a-x.md=the text")
	originalsStart(t, e, "the text")
	server.wantFiles(t)
	originalsNothing(t, e)
}

// The server lets nobody read the claimed original, so nobody knows its text.
func TestSourceOriginalsRefusedAfterTheClaim(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text")
	e, start := sftpWritingEngine(t, server)
	server.leaveOriginal(t, e, 0)
	server.refuseClaimed("1a-x.md")
	_, err := start()
	server.onLook(nil)
	wantRefused(t, err, "1a-x.md")
	server.wantFiles(t, "/prompts/1a-x.md=the text")
	originalsNothing(t, e)
	server.wantFiles(t)
}

// The place is the folder and nothing else, so a new password or a longer time limit
// ends no mark. An SFTP account is part of it, because each can have its own root.
func TestSourceOriginalsPlace(t *testing.T) {
	s := quietSettings(t, nil)
	sftp := sourceConfig{ID: "drop", Kind: "sftp", Snapshot: "move", Fields: map[string]any{"host": "files.example.com", "port": 22, "user": "night", "path": "/prompts"}}
	s3 := sourceConfig{ID: "drop", Kind: "s3", Snapshot: "move", Fields: map[string]any{"endpoint": "https://s3.example.com", "bucket": "night", "prefix": "team/", "inbox": "inbox/"}}
	folder := sourceConfig{ID: "drop", Kind: "folder", Snapshot: "move", Fields: map[string]any{"path": "/srv/share", "inbox": "inbox"}}
	with := func(config sourceConfig, key string, value any) sourceConfig {
		fields := map[string]any{}
		for name, field := range config.Fields {
			fields[name] = field
		}
		fields[key] = value
		config.Fields = fields
		return config
	}
	for what, test := range map[string]struct {
		before, after sourceConfig
		same          bool
	}{
		"SFTP password":     {sftp, with(sftp, "password", "other"), true},
		"SFTP account":      {sftp, with(sftp, "user", "other"), false},
		"SFTP host in caps": {sftp, with(sftp, "host", "Files.Example.com"), true},
		"SFTP default port": {sftp, with(sftp, "port", nil), true},
		"SFTP host":         {sftp, with(sftp, "host", "other.example.com"), false},
		"SFTP port":         {sftp, with(sftp, "port", 2222), false},
		"SFTP path":         {sftp, with(sftp, "path", "/other"), false},
		"S3 access key":     {s3, with(s3, "access_key_id", "other"), true},
		"S3 endpoint":       {s3, with(s3, "endpoint", ""), false},
		"S3 bucket":         {s3, with(s3, "bucket", "other"), false},
		"S3 prefix":         {s3, with(s3, "prefix", "other/"), false},
		"S3 inbox":          {s3, with(s3, "inbox", "other/"), false},
		"folder outputs":    {folder, with(folder, "outputs", "out"), true},
		"folder path":       {folder, with(folder, "path", "/srv/other"), false},
		"folder inbox":      {folder, with(folder, "inbox", "other"), false},
	} {
		before, after := originalPlace(test.before, s), originalPlace(test.after, s)
		if before == "" || after == "" || (before == after) != test.same {
			t.Errorf("%s: %q and %q, want the same %t", what, before, after, test.same)
		}
	}
	sftp.ReadOnly, s3.Snapshot = true, "keep"
	if originalPlace(sftp, s) != "" || originalPlace(s3, s) != "" {
		t.Error("a source that keeps its files has a place")
	}
}

var _ = addEventCases(eventCase{event: "prompt.deleted", variant: "left original", cause: func(t *testing.T, got *capturedEvents) {
	root, inbox := oldInbox(t)
	e, _ := folderClaimEngine(t, root)
	leaveInFolder(t, e, "shared", inbox)
	first := e.runs[0].ID
	originalsNothing(t, e)
	if removed := got.named("prompt.deleted"); len(removed) != 1 || removed[0].Run != first || !is(removed[0], "file", "1a-x.md") || !is(removed[0], "source", "shared") {
		t.Fatalf("the events are %+v, want one of the run %s", removed, first)
	}
	write(t, filepath.Join(inbox, "1a-x.md"), "the text")
	ageFile(t, filepath.Join(inbox, "1a-x.md"), time.Hour)
	leaveInFolder(t, e, "shared", inbox)
	second := e.runs[0].ID
	write(t, filepath.Join(inbox, "1b-q.md"), "q")
	originalsStart(t, e, "q") // The original goes away with a run of another prompt.
	if removed := got.named("prompt.deleted"); len(removed) != 2 || removed[1].Run != second {
		t.Fatalf("the events are %+v, want a second one of the run %s", removed, second)
	}
}})
