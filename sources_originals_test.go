package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// The copy of a prompt runs from the chain while its original has to stay in its
// source. These tests say that the original does not run as well, whatever kept
// it there. What must run all the same is in sources_originals_new_test.go.

// originalsStart is a start that runs exactly these texts, in any order.
func originalsStart(t *testing.T, e *engine, want ...string) {
	t.Helper()
	ran, err := startedTexts(t, e, 0)
	if err != nil {
		t.Fatalf("the start = %v, want a run of %q", err, want)
	}
	slices.Sort(ran)
	slices.Sort(want)
	if !slices.Equal(ran, want) {
		t.Fatalf("the run has %q, want %q", ran, want)
	}
}

// originalsNothing is a start that finds nothing to run.
func originalsNothing(t *testing.T, e *engine) {
	t.Helper()
	unreadNothing(t, func() ([]string, error) { return startedTexts(t, e, 0) })
}

// originalsReopened is a NightAgent that was stopped and started again, with its
// runs from the disk and the same source.
func originalsReopened(t *testing.T, e *engine, src source) *engine {
	t.Helper()
	s := e.s
	e.close()
	again := withSources(t, s, src)
	for _, r := range again.runs {
		r.Finished = time.Now()
	}
	return again
}

// originalsMarks counts the marks in the saved runs.
func originalsMarks(t *testing.T, e *engine) int {
	t.Helper()
	marks := 0
	for _, r := range e.runs {
		raw, err := os.ReadFile(e.statePath(r.ID))
		must(t, err)
		marks += strings.Count(string(raw), `"original_left": `)
	}
	return marks
}

// remove deletes a file of the folder, as its uploader does.
func (s *sftpClaimServer) remove(t *testing.T, name string) {
	t.Helper()
	s.do(t, func(conn *sftpConn) { must(t, conn.Remove("/prompts/"+name)) })
}

// refuseMove is a server that lets nobody move this prompt.
func (s *sftpClaimServer) refuseMove(name string) {
	s.hook(func(method, from, _ string) error {
		if strings.HasSuffix(method, "Rename") && from == "/prompts/"+name {
			return os.ErrPermission
		}
		return nil
	}, nil)
}

// unlisted is a server that does not list the folder.
func (s *sftpClaimServer) unlisted() {
	s.onLook(func(method, name string) error {
		if method == "List" && name == "/prompts" {
			return os.ErrPermission
		}
		return nil
	})
}

// leaveOriginal makes a run of the copy of 1a-x.md, which began this long ago,
// while its original has to stay in the folder.
func (s *sftpClaimServer) leaveOriginal(t *testing.T, e *engine, ago time.Duration) {
	t.Helper()
	sftpQueueCopy(t, e, "1a-x.md")
	s.unlisted()
	ran, err := startedTexts(t, e, ago)
	s.onLook(nil)
	if err != nil || !slices.Equal(ran, []string{"the text"}) {
		t.Fatalf("the run of the copy has %q, %v", ran, err)
	}
	s.wantFiles(t, "/prompts/1a-x.md=the text")
}

// The server does not let NightAgent move another prompt, so the claim fails and
// gives the original back. The copy runs all the same.
func TestSourceOriginalsLeftByARefusedClaim(t *testing.T) {
	for what, reopen := range map[string]bool{"the same service": false, "after a restart": true} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-x.md", "the text", "1b-q.md", "q")
			e, _ := sftpWritingEngine(t, server)
			sftpQueueCopy(t, e, "1a-x.md")
			server.refuseMove("1b-q.md")
			originalsStart(t, e, "the text")
			server.wantFiles(t, "/prompts/1a-x.md=the text", "/prompts/1b-q.md=q")
			server.hook(nil, nil)
			server.remove(t, "1b-q.md")
			if reopen {
				src := server.source(t, func(config *sourceConfig) { *config = e.currentSources().byID["drop"].Config() })
				src.settings = e.s
				e = originalsReopened(t, e, src)
			}
			originalsNothing(t, e)
			server.wantFiles(t)
			if marks := originalsMarks(t, e); marks != 0 {
				t.Fatalf("%d marks stay after the original is gone", marks)
			}
		})
	}
}

// foundCut says whether the first start after a cut is the one that finds it. A cut
// after the last answer of a start harms nothing there, and a busy machine can start
// again before the pool sees that its connection is gone. Only that one may fail.
func foundCut(cut bool, again int, err error) bool {
	return cut && again == 0 && strings.Contains(err.Error(), "EOF")
}

// The connection is lost at any question of the start that runs the copy. Each
// text runs once, and nothing stays.
func TestSourceOriginalsLeftByALostConnection(t *testing.T) {
	for _, done := range []bool{false, true} {
		for number := 1; ; number++ {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-x.md", "the text", "1b-q.md", "q")
			e, start := sftpWritingEngine(t, server)
			sftpQueueCopy(t, e, "1a-x.md")
			reached := server.cutAt(number, done)
			all, err := start()
			must(t, err)
			cut := reached()
			server.hook(nil, nil)
			server.onLook(nil)
			for again := range 3 {
				ran, err := start()
				if err != nil && !nothingToStart(err) && !foundCut(cut, again, err) {
					t.Fatalf("cut at %d, done %t, start %d after it: %v", number, done, again, err)
				}
				all = append(all, ran...)
			}
			if slices.Sort(all); !slices.Equal(all, []string{"q", "the text"}) {
				t.Fatalf("cut at %d, done %t: the runs have %q", number, done, all)
			}
			server.wantFiles(t)
			if !cut {
				if number < 20 {
					t.Fatalf("only %d questions were cut", number-1)
				}
				break
			}
		}
	}
}

// The connection is lost at any question of the start that takes the original
// away, alone or together with another prompt.
func TestSourceOriginalsLeftByACutRemoval(t *testing.T) {
	for _, other := range []bool{false, true} {
		for _, done := range []bool{true, false} {
			if other && !done {
				continue // It takes time, and the cut without another prompt covers it.
			}
			for number := 1; ; number++ {
				server := startSFTPClaimServer(t)
				server.put(t, "1a-x.md", "the text")
				e, start := sftpWritingEngine(t, server)
				server.leaveOriginal(t, e, 0)
				var want, all []string
				if other {
					server.put(t, "1b-q.md", "q")
					want = []string{"q"}
				}
				reached := server.cutAt(number, done)
				ran, err := start()
				cut := reached()
				server.hook(nil, nil)
				server.onLook(nil)
				if err != nil && !cut && !nothingToStart(err) {
					t.Fatalf("the start without a cut = %v", err)
				}
				all = append(all, ran...)
				for again := range 3 {
					if ran, err = start(); err != nil && !nothingToStart(err) && !foundCut(cut, again, err) {
						t.Fatalf("cut at %d, done %t, start %d after it: %v", number, done, again, err)
					}
					all = append(all, ran...)
				}
				if !slices.Equal(all, want) {
					t.Fatalf("cut at %d, done %t, another prompt %t: the runs have %q", number, done, other, all)
				}
				server.wantFiles(t)
				if marks := originalsMarks(t, e); marks != 0 {
					t.Fatalf("cut at %d, done %t: %d marks stay", number, done, marks)
				}
				if !cut {
					if number < 20 {
						t.Fatalf("only %d questions were cut", number-1)
					}
					break
				}
			}
		}
	}
}

// When no run is made, the original goes back with the others, and its mark stays.
func TestSourceOriginalsLeftByAStartWithoutARun(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text")
	e, _ := sftpWritingEngine(t, server)
	server.leaveOriginal(t, e, 0)
	server.put(t, "1b-q.md", "q")
	refused := errors.New("not now")
	e.mu.Lock()
	_, err := e.triggerAgreed("manual", time.Now(), func([]prompt) error { return refused })
	e.mu.Unlock()
	if !errors.Is(err, refused) {
		t.Fatalf("the start = %v", err)
	}
	server.wantFiles(t, "/prompts/1a-x.md=the text", "/prompts/1b-q.md=q")
	if marks := originalsMarks(t, e); marks != 1 {
		t.Fatalf("%d marks", marks)
	}
	originalsStart(t, e, "q")
	server.wantFiles(t)
	if marks := originalsMarks(t, e); marks != 0 {
		t.Fatalf("%d marks stay after the run", marks)
	}
}

// Another prompt is invalid, so the source is skipped and the copy runs alone.
func TestSourceOriginalsLeftBesideAnInvalidPrompt(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text", "1b-q.md", "")
	e, _ := sftpWritingEngine(t, server)
	sftpQueueCopy(t, e, "1a-x.md")
	originalsStart(t, e, "the text")
	server.put(t, "1b-q.md", "q")
	originalsStart(t, e, "q")
	server.wantFiles(t)
	originalsNothing(t, e)
}

// Nothing is known about the source when the copy runs.
func TestSourceOriginalsLeftByASourceOutOfReach(t *testing.T) {
	for what, cut := range map[string]func(*sftpClaimServer){
		"List fails": (*sftpClaimServer).unlisted,
		"Begin fails": func(server *sftpClaimServer) {
			server.onLook(func(string, string) error { return os.ErrPermission })
		},
		"no connection": func(server *sftpClaimServer) {
			server.onLook(func(string, string) error { server.Drop(); return os.ErrPermission })
		},
	} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-x.md", "the text", "1b-q.md", "q")
			e, _ := sftpWritingEngine(t, server)
			sftpQueueCopy(t, e, "1a-x.md")
			cut(server)
			originalsStart(t, e, "the text")
			server.onLook(nil)
			originalsStart(t, e, "q")
			server.wantFiles(t)
			originalsNothing(t, e)
		})
	}
}

// Another NightAgent has a prompt of the name chain of the original, so the
// original stays in the folder as well.
func TestSourceOriginalsLeftInAHeldChain(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text", "2a-y.md", "y")
	other := server.source(t, nil)
	lease, err := other.Begin(ctx, sourceStart{Token: "night", Instance: "other"})
	must(t, err)
	entries := sftpClaimRead(t, other)[1:]
	lost, err := other.Claim(ctx, lease, entries)
	if err != nil || len(lost) != 0 {
		t.Fatalf("the other claim lost %+v, %v", lost, err)
	}
	e, _ := sftpWritingEngine(t, server)
	sftpQueueCopy(t, e, "1a-x.md")
	originalsStart(t, e, "the text")
	originalsNothing(t, e)
	if left := other.Finish(ctx, lease, true, entries); len(left) != 0 {
		t.Fatalf("the other left %+v", left)
	}
	server.wantFiles(t, "/prompts/1a-x.md=the text")
	originalsNothing(t, e)
	server.wantFiles(t)
}

// The first start claims the original, but its copy has to stay in the chain, and
// the end of the claim is lost. The second one runs the copy without the source.
// The third one finds the claim, whose run does not have the prompt.
func TestSourceOriginalsLeftByAnEarlierClaim(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text", "1b-q.md", "q")
	e, _ := sftpWritingEngine(t, server)
	invalid := queuedPrompt(1, "empty.md", "a", "upload", "", "")
	behind := queuedPrompt(2, "1a-x.md", "a", "source", "1a-x.md", "the text", invalid.entry.ID)
	behind.entry.Source = "drop"
	e.mu.Lock()
	withQueue(t, e, invalid, behind)
	e.mu.Unlock()
	save := saveNewRun
	t.Cleanup(func() { saveNewRun = save })
	saveNewRun = func(e *engine, r *run) error { // From here on the server cannot be reached.
		server.onLook(func(string, string) error { server.Drop(); return os.ErrPermission })
		return save(e, r)
	}
	originalsStart(t, e, "q")
	queueWant(t, queueCall(t, e, http.MethodDelete, "/api/queue/"+invalid.entry.ID, "{}"), http.StatusOK, "")
	originalsStart(t, e, "the text")
	server.onLook(nil)
	originalsNothing(t, e)
	server.wantFiles(t)
	originalsNothing(t, e)
}

// A folder source behaves in the same way.
func TestSourceOriginalsLeftInAFolder(t *testing.T) {
	for what, reopen := range map[string]bool{"the same service": false, "after a restart": true} {
		t.Run(what, func(t *testing.T) {
			root, inbox := sharedInbox(t, map[string]string{"1a-x.md": "the text", "1b-q.md": ""})
			files := filepath.Join(inbox, "1a-x.files")
			must(t, os.Mkdir(files, 0750))
			write(t, filepath.Join(files, "data.txt"), "data")
			e, _ := folderClaimEngine(t, root)
			ageFile(t, filepath.Join(inbox, "1a-x.md"), time.Hour)
			queueCopyOf(t, e, "shared", "1a-x.md")
			originalsStart(t, e, "the text")
			if reopen {
				e = reopenShared(t, e, root)
			}
			write(t, filepath.Join(inbox, "1b-q.md"), "q")
			originalsStart(t, e, "q")
			if names := inboxNames(t, inbox); len(names) != 0 {
				t.Fatalf("the inbox has %q", names)
			}
			originalsNothing(t, e)
		})
	}
}

// Without another prompt the original goes away all the same, and no run is made.
func TestSourceOriginalsLeftAloneInAFolder(t *testing.T) {
	root, inbox := sharedInbox(t, map[string]string{"1a-x.md": "the text", "1b-q.md": ""})
	e, _ := folderClaimEngine(t, root)
	ageFile(t, filepath.Join(inbox, "1a-x.md"), time.Hour)
	queueCopyOf(t, e, "shared", "1a-x.md")
	originalsStart(t, e, "the text")
	must(t, os.Remove(filepath.Join(inbox, "1b-q.md")))
	originalsNothing(t, e)
	if names := inboxNames(t, inbox); len(names) != 0 {
		t.Fatalf("the inbox has %q", names)
	}
}

func ageFile(t *testing.T, name string, age time.Duration) {
	t.Helper()
	must(t, os.Chtimes(name, time.Now(), time.Now().Add(-age)))
}

func TestSourceOriginalsLeftInABucket(t *testing.T) {
	fake := newFakeS3(t)
	fake.putAt("team/inbox/1a-x.md", "the text", time.Now().Add(-time.Hour))
	fake.putAt("team/inbox/1b-q.md", "", time.Now().Add(-time.Hour))
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	e := withSources(t, s, nightS3(t, s, fake, "bucket"))
	queueCopyOf(t, e, "bucket", "1a-x.md")
	originalsStart(t, e, "the text")
	fake.drop("team/inbox/1b-q.md")
	originalsNothing(t, e)
	if left := fake.keys("team/inbox/"); len(left) != 0 {
		t.Fatalf("the bucket has %q", left)
	}
	// An object that is uploaded again is a new prompt.
	fake.putAt("team/inbox/1a-x.md", "the text", time.Now().Add(-time.Hour))
	originalsStart(t, e, "the text")
}

// switchSource switches a source on or off.
func switchSource(t *testing.T, e *engine, id string, on bool) {
	t.Helper()
	changeSource(t, e, id, func(config *sourceConfig) { config.Enabled = on })
}

// The copy runs while its source is switched off for a while.
func TestSourceOriginalsLeftByASourceThatIsOff(t *testing.T) {
	t.Run("SFTP", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-x.md", "the text")
		e, _ := sftpWritingEngine(t, server)
		sftpQueueCopy(t, e, "1a-x.md")
		switchSource(t, e, "drop", false)
		originalsStart(t, e, "the text")
		server.wantFiles(t, "/prompts/1a-x.md=the text")
		switchSource(t, e, "drop", true)
		originalsNothing(t, e)
		server.wantFiles(t)
	})
	t.Run("the Inbox", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		inbox := s.folder("inbox")
		write(t, filepath.Join(inbox, "1a-x.md"), "the text")
		ageFile(t, filepath.Join(inbox, "1a-x.md"), time.Hour)
		queueCopyOf(t, e, "", "1a-x.md")
		switchSource(t, e, defaultSourceID, false)
		originalsStart(t, e, "the text")
		if text := fileText(t, filepath.Join(inbox, "1a-x.md")); text != "the text" {
			t.Fatalf("the original has %q", text)
		}
		switchSource(t, e, defaultSourceID, true)
		originalsNothing(t, e)
		if names := inboxNames(t, inbox); len(names) != 0 {
			t.Fatalf("the inbox has %q", names)
		}
	})
}

// The server refuses to read the only other prompt once it is claimed. No run is
// made that could name it, so the start ends as the error that does, also when one
// that is still written was found before it.
func TestSourceOriginalsLeftBesideARefusedPrompt(t *testing.T) {
	for what, writing := range map[string]bool{"alone": false, "and one is written": true} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-x.md", "the text")
			e, start := sftpWritingEngine(t, server)
			server.leaveOriginal(t, e, 0)
			server.put(t, "1b-q.md", "q")
			want := []string{"/prompts/1b-q.md=q"}
			if writing {
				server.put(t, "1c-big.md", "a part")
				want = append(want, "/prompts/1c-big.md=a part")
			}
			second := 0
			server.onLook(func(method, name string) error {
				if method == "Open" && strings.Contains(name, "/claims/") && strings.HasSuffix(name, "/1b-q.md") {
					return sftp.ErrSSHFxPermissionDenied
				}
				if method == "Read" && strings.HasSuffix(name, "/1c-big.md") {
					second++
					server.setTime(name, time.Now().Add(time.Duration(second)*time.Minute))
				}
				return nil
			})
			_, err := start()
			server.onLook(nil)
			wantRefused(t, err, "1b-q.md")
			if state := e.sourceStates["drop"]; !state.LastReadFailed || !strings.Contains(state.LastError, "1b-q.md") {
				t.Errorf("the source has the error %q, failed %t", state.LastError, state.LastReadFailed)
			}
			server.wantFiles(t, want...)
			if marks := originalsMarks(t, e); marks != 0 {
				t.Errorf("%d marks stay after the original is gone", marks)
			}
			if writing {
				server.remove(t, "1c-big.md")
			}
			originalsStart(t, e, "q")
			server.wantFiles(t)
		})
	}
}

// A step of the run can go back to the chain and hold its name there without
// removing the file. What its first run left goes away all the same.
func TestSourceOriginalsLeftByAStepThatWentBack(t *testing.T) {
	now := time.Now()
	text := digest([]byte("the text"))
	e := &engine{
		queue: &queueState{Entries: []queueEntry{{From: "run", Source: "drop", File: "1a-x.md", Digest: text}}},
		runs: []*run{
			{Started: now.Add(-time.Minute), Steps: []*step{{Name: "1a-x.md", Source: "drop", SourceDigest: text, OriginalLeft: "here"}}},
			{Started: now.Add(-time.Hour), Steps: []*step{
				{Name: "x.md", File: "1a-x.md", Source: "drop", SourceDigest: text, OriginalLeft: "here"},
				{Name: "1b-there.md", Source: "drop", SourceDigest: text, OriginalLeft: "there"},
				{Name: "1c-old.md", Source: "drop", OriginalLeft: "here"},
				{Name: "1d-taken.md", Source: "drop", SourceDigest: text},
			}},
		},
	}
	holds := sourceHolds{queue: sourceQueueHolds(e.queue), left: leftOriginals(e.runs, map[string]string{"drop": "here"})}
	for what, test := range map[string]struct {
		entry        sourceEntry
		held, remove bool
	}{
		"from before both runs":  {sourceEntry{Name: "1a-x.md", Digest: text, Changed: now.Add(-2 * time.Hour)}, true, true},
		"from between the runs":  {sourceEntry{Name: "1a-x.md", Digest: text, Changed: now.Add(-30 * time.Minute)}, true, true},
		"from after both runs":   {sourceEntry{Name: "1a-x.md", Digest: text, Changed: now}, true, false}, // the queue has it
		"not read":               {sourceEntry{Name: "1a-x.md", Changed: now.Add(-2 * time.Hour)}, false, false},
		"left in another folder": {sourceEntry{Name: "1b-there.md", Digest: text, Changed: now.Add(-2 * time.Hour)}, false, false},
		"its text is not known":  {sourceEntry{Name: "1c-old.md", Digest: text, Changed: now.Add(-2 * time.Hour)}, false, false},
		"the start took it":      {sourceEntry{Name: "1d-taken.md", Digest: text, Changed: now.Add(-2 * time.Hour)}, false, false},
	} {
		if hold, held := holds.of("drop", test.entry); held != test.held || hold.remove != test.remove {
			t.Errorf("%s: held %t and removed %t, want %t and %t", what, held, hold.remove, test.held, test.remove)
		}
	}
	if _, held := holds.of("other", sourceEntry{Name: "1a-x.md", Digest: text, Changed: now.Add(-2 * time.Hour)}); held {
		t.Error("the prompt of another source is held")
	}
}
