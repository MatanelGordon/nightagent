package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// sftpWritingEngine is an engine with the prompts of an SFTP server as its one
// source. start makes a start and gives the texts of its run.
func sftpWritingEngine(t *testing.T, server *sftpClaimServer) (e *engine, start func() ([]string, error)) {
	t.Helper()
	src := server.source(t, func(config *sourceConfig) { config.ScheduleByName, config.Timeout = true, 10*time.Second })
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src.settings = s
	e = withSources(t, s, src)
	return e, func() ([]string, error) {
		t.Helper()
		return startedTexts(t, e, 0)
	}
}

// startedTexts makes a start whose run began this long ago, and gives the texts
// of the run, which is over then.
func startedTexts(t *testing.T, e *engine, ago time.Duration) ([]string, error) {
	t.Helper()
	e.mu.Lock()
	r, err := e.trigger("manual", time.Now().Add(-ago))
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var texts []string
	for _, step := range r.Steps {
		raw, err := os.ReadFile(filepath.Join(e.s.folder("archive"), r.ID, step.Name))
		must(t, err)
		texts = append(texts, string(raw))
	}
	locked(e, r.ID, func(r *run) { r.Finished = time.Now() }) // so that the next one can start
	return texts, nil
}

// writing gives every file whose path has part a new time at each read, as an
// upload does that is still open.
func (s *sftpClaimServer) writing(part string) {
	second := 0
	s.onLook(func(method, name string) error {
		if method == "Read" && strings.Contains(name, part) {
			second++
			s.setTime(name, time.Now().Add(time.Duration(second)*time.Minute))
		}
		return nil
	})
}

// keptReports are the reports of what stayed in the sources, and of every start
// that skipped one, as one text.
func keptReports(log *capturedEvents) string {
	return fmt.Sprintf("%+v", append(log.named("prompt.kept"), log.named("source.skipped")...))
}

func sftpQueueCopy(t *testing.T, e *engine, name string) {
	t.Helper()
	queueCopyOf(t, e, "drop", name)
}

func queueCopyOf(t *testing.T, e *engine, source, name string) {
	t.Helper()
	if answer := send(e, http.MethodPost, "/api/queue", `{"source":"`+source+`","file":"`+name+`","new_chain":true}`, nil); answer.Code != http.StatusCreated {
		t.Errorf("the prompt was not added to the chain: %d %s", answer.Code, answer.Body)
	}
}

// A prompt that somebody writes to while the start reads it must not end the
// collection: the copy of another one would run, and its original would stay and
// run again.
func TestSourceCollectLeavesAPromptThatIsWritten(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text", "2a-next.md", "next", "1b-first.md", "first", "2b-big.md", "a part")
	e, start := sftpWritingEngine(t, server)
	sftpQueueCopy(t, e, "1a-x.md")
	server.writing("/2b-big.md")
	log := captureEvents(t)
	ran, err := start()
	slices.Sort(ran)
	if err != nil || !slices.Equal(ran, []string{"next", "the text"}) {
		t.Fatalf("the run has %q, %v", ran, err)
	}
	server.wantFiles(t, "/prompts/1b-first.md=first", "/prompts/2b-big.md=a part")
	for _, name := range []string{"1b-first.md", "2b-big.md"} {
		if text := keptReports(log); !strings.Contains(text, name) || !strings.Contains(text, "being_written") {
			t.Fatalf("%s is not reported:\n%s", name, text)
		}
	}
	// Nothing else is there now, so the start must say so, and come again soon.
	_, err = start()
	if !errors.Is(err, errSFTPBeingWritten) || !strings.Contains(err.Error(), "2b-big.md") || sourceUseCounts(err) {
		t.Fatalf("the start with nothing else = %v", err)
	}
	server.onLook(nil)
	server.put(t, "2b-big.md", "all of it")
	if ran, err = start(); err != nil || !slices.Equal(ran, []string{"first", "all of it"}) {
		t.Fatalf("the last run has %q, %v", ran, err)
	}
	server.wantFiles(t)
}

// A mistake in another prompt still skips the source, as in every kind of source.
func TestSourceCollectInvalidPromptStillSkips(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-empty.md", "", "1b-big.md", "a part")
	_, start := sftpWritingEngine(t, server)
	server.writing("/1b-big.md")
	_, err := start()
	var failed *startError
	if !errors.As(err, &failed) || failed.Reason != "invalid_prompt" || failed.File != "1a-empty.md" {
		t.Fatalf("the start = %v", err)
	}
}

// The name of a prompt can hold the password, which no report repeats.
func TestSourceCollectWrittenPromptHidesThePassword(t *testing.T) {
	server := startSFTPClaimServer(t)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	server.put(t, "1a-x.md", "the text", "1b-"+password+".md", "a part")
	src := server.source(t, func(config *sourceConfig) {
		config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
		config.ScheduleByName, config.Timeout = true, 10*time.Second
	})
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src.settings = s
	e := withSources(t, s, src)
	server.writing("/1b-")
	log := captureEvents(t)
	r, err := triggered(e, "manual")
	must(t, err)
	locked(e, r.ID, func(r *run) { r.Finished = time.Now() })
	_, err = triggered(e, "manual")
	if !errors.Is(err, errSFTPBeingWritten) || sftpHolds(err.Error(), password) {
		t.Fatalf("the start with nothing else is wrong, or it has the password")
	}
	if text := keptReports(log); !strings.Contains(text, "being_written") || sftpHolds(text, password) {
		t.Fatal("the events do not name what was left, or they have the password")
	}
}

// A prompt can go into the chain while the start waits for another one of its
// name chain. When that chain is lost then, the copy must not run while the
// original stays unseen.
func TestSourceCollectSeesACopyOfALostPrompt(t *testing.T) {
	for what, others := range map[string][]string{"nothing else is there": nil, "another chain is taken": {"1b-other.md", "other"}} {
		t.Run(what, func(t *testing.T) {
			quietFor(t, 2*time.Second)
			server := startSFTPClaimServer(t)
			server.put(t, append([]string{"1a-x.md", "the text", "2a-big.md", "a part"}, others...)...)
			server.fresh("2a-big.md")
			e, start := sftpWritingEngine(t, server)
			claiming, queued := make(chan struct{}), make(chan struct{})
			first := true
			server.hook(nil, func(method, _, _ string) error {
				if method == "Mkdir" && first {
					first = false
					close(claiming)
				}
				return nil
			})
			go func() {
				defer close(queued)
				<-claiming
				sftpQueueCopy(t, e, "1a-x.md")
				server.showTime("/prompts/2a-big.md", time.Now().Add(time.Minute))
			}()
			var all []string
			ran, err := start()
			var failed *startError
			if err != nil && (!errors.As(err, &failed) || !failed.Busy) {
				t.Fatalf("the first start = %v", err)
			}
			all = append(all, ran...)
			<-queued
			server.put(t, "2a-big.md", "all of it")
			for range 2 {
				ran, err = start()
				if err != nil && (!errors.As(err, &failed) || failed.Reason != "nothing") {
					t.Fatal(err)
				}
				all = append(all, ran...)
			}
			want := []string{"all of it", "the text"}
			if others != nil {
				want = []string{"all of it", "other", "the text"}
			}
			if slices.Sort(all); !slices.Equal(all, want) {
				t.Fatalf("the runs have %q, want %q", all, want)
			}
			server.wantFiles(t)
		})
	}
}

// A claim of an earlier start that cannot be ended holds its chain. A start that
// takes nothing for that reason is not one that found nothing.
func TestSourceCollectNamesAClaimThatStays(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "one")
	_, start := sftpWritingEngine(t, server)
	server.hook(func(method, _, _ string) error {
		if method == "Remove" {
			return os.ErrPermission
		}
		return nil
	}, nil)
	if ran, err := start(); err != nil || !slices.Equal(ran, []string{"one"}) {
		t.Fatalf("the first run has %q, %v", ran, err)
	}
	server.hook(nil, nil)
	server.put(t, "2a-next.md", "next")
	server.writing("/claims/")
	_, err := start()
	var failed *startError
	if !errors.As(err, &failed) || failed.Reason != "error" || !strings.Contains(err.Error(), "1a-one.md") {
		t.Fatalf("the start behind the claim = %v", err)
	}
	server.onLook(nil)
	if ran, err := start(); err != nil || !slices.Equal(ran, []string{"next"}) {
		t.Fatalf("the last run has %q, %v", ran, err)
	}
	server.wantFiles(t)
}

// Begin sets a file aside, and then an invalid prompt skips the source. The chain
// still makes its run, and that run names the file.
func TestSourceCollectSkippedSourceNamesWhatBeginSetAside(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text")
	e, start := sftpWritingEngine(t, server)
	sftpQueueCopy(t, e, "1a-x.md")
	instance, err := sourceInstance(e.s)
	must(t, err)
	server.do(t, func(conn *sftpConn) { // Its text ran, and the run is not known any more.
		_, err := sftpMakeFolders(conn, "/prompts", sftpClaimFolder(instance, "gone", "drop")...)
		must(t, err)
		sftpTestPut(t, conn, sftpClaimPath(instance, "gone", "drop", "1z-old.md"+sftpRanMark), "old")
	})
	server.put(t, "1b-invalid.md", "---\nmodel: [\n---\ntext")
	log := captureEvents(t)
	ran, err := start()
	if err != nil || !slices.Equal(ran, []string{"the text"}) || len(log.named("source.skipped")) != 1 {
		t.Fatalf("the run has %q, %v, skipped = %+v", ran, err, log.named("source.skipped"))
	}
	if files := strings.Join(server.files(t, "/prompts"), " "); !strings.Contains(files, "/"+sftpReplacedFolder+"/gone/1z-old.md=old") {
		t.Fatalf("files on the server = %s, want the old one set aside", files)
	}
	if text := keptReports(log); !strings.Contains(text, "1z-old.md") || !strings.Contains(text, "set_aside") {
		t.Fatalf("1z-old.md is not reported:\n%s", text)
	}
}
