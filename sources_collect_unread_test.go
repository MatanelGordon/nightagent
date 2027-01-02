package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// unreadNothing says that a start found nothing to run.
func unreadNothing(t *testing.T, start func() ([]string, error)) {
	t.Helper()
	ran, err := start()
	var failed *startError
	if !errors.As(err, &failed) || failed.Reason != "nothing" {
		t.Fatalf("the start ran %q, %v, want nothing to run", ran, err)
	}
}

// The copy of a prompt is in the queue, and only the time of the original
// changes while the start reads it. Its text runs once.
func TestSourceCollectQueuedOriginalTimeChanges(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text")
	e, start := sftpWritingEngine(t, server)
	sftpQueueCopy(t, e, "1a-x.md")
	changed := false
	server.onLook(func(method, name string) error {
		if method == "Read" && name == "/prompts/1a-x.md" && !changed {
			changed = true
			server.setTime(name, time.Now().Add(-30*time.Minute))
		}
		return nil
	})
	if ran, err := start(); err != nil || !slices.Equal(ran, []string{"the text"}) || !changed {
		t.Fatalf("the run has %q, %v", ran, err)
	}
	server.wantFiles(t)
	unreadNothing(t, start)
}

// The original changes in every read, so it is claimed without its text. The
// next start compares it with the run: the same text is deleted, and another one
// never ran, so it goes back and runs.
func TestSourceCollectQueuedOriginalStaysUnread(t *testing.T) {
	for what, text := range map[string]string{"only its time changed": "", "it has another text": "the new text"} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-x.md", "the text", "2a-next.md", "next")
			e, start := sftpWritingEngine(t, server)
			sftpQueueCopy(t, e, "1a-x.md")
			server.writing("1a-x.md")
			ran, err := start()
			if slices.Sort(ran); err != nil || !slices.Equal(ran, []string{"next", "the text"}) {
				t.Fatalf("the run has %q, %v", ran, err)
			}
			server.onLook(nil)
			kept := server.files(t, "/prompts")
			if len(kept) != 1 || !strings.Contains(kept[0], "/"+sftpClaimsFolder+"/") || !strings.HasSuffix(kept[0], "/1a-x.md=the text") {
				t.Fatalf("files on the server = %q, want the original claimed", kept)
			}
			if text == "" {
				unreadNothing(t, start)
				server.wantFiles(t)
				return
			}
			server.do(t, func(conn *sftpConn) {
				name, _, _ := strings.Cut(kept[0], "=")
				sftpTestPut(t, conn, name, text)
				must(t, conn.Chtimes(name, time.Now(), time.Now().Add(-time.Hour)))
			})
			if ran, err = start(); err != nil || !slices.Equal(ran, []string{text}) {
				t.Fatalf("the next run has %q, %v", ran, err)
			}
			server.wantFiles(t)
		})
	}
}

// Another prompt disappears after the listing. Only its own chain waits, and the
// original of the copy is still taken.
func TestSourceCollectQueuedOriginalOtherGone(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text", "1b-y.md", "gone", "2b-z.md", "last", "1c-w.md", "other")
	e, start := sftpWritingEngine(t, server)
	sftpQueueCopy(t, e, "1a-x.md")
	// goneInRead deletes a prompt while another one is read.
	goneInRead := func(read, gone string) {
		once := false
		server.onLook(func(method, name string) error {
			if method == "Read" && name == "/prompts/"+read && !once {
				once = true
				return server.cmd.Filecmd(sftp.NewRequest("Remove", "/prompts/"+gone))
			}
			return nil
		})
	}
	goneInRead("1a-x.md", "1b-y.md")
	log := captureEvents(t)
	ran, err := start()
	if slices.Sort(ran); err != nil || !slices.Equal(ran, []string{"other", "the text"}) {
		t.Fatalf("the run has %q, %v", ran, err)
	}
	server.wantFiles(t, "/prompts/2b-z.md=last")
	if text := keptReports(log); !strings.Contains(text, "2b-z.md") || !strings.Contains(text, "1b-y.md: "+errPromptGone.Error()) {
		t.Fatalf("2b-z.md is not reported:\n%s", text)
	}
	server.onLook(nil)
	if ran, err = start(); err != nil || !slices.Equal(ran, []string{"last"}) {
		t.Fatalf("the next run has %q, %v", ran, err)
	}
	// A prompt that disappears alone leaves nothing behind, so nothing waits: it
	// can be gone for the first look of the read, or only when the read opens it.
	for _, at := range []string{"Lstat", "Open"} {
		server.put(t, "1d-alone.md", "gone")
		once := false
		server.onLook(func(method, name string) error {
			if method == at && name == "/prompts/1d-alone.md" && !once {
				once = true
				return server.cmd.Filecmd(sftp.NewRequest("Remove", name))
			}
			return nil
		})
		unreadNothing(t, start)
		if !once {
			t.Fatalf("the prompt did not disappear at the %s of the read", at)
		}
	}
}

// The copy goes into the queue while its original changes in the read. The start
// did not know it when it began, so it has to ask again.
func TestSourceCollectQueuedOriginalAddedMeanwhile(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text", "1b-other.md", "other")
	e, start := sftpWritingEngine(t, server)
	first := true
	server.mu.Lock()
	server.slow = func(name string) { // It comes without the lock, so the queue can read as well.
		server.mu.Lock()
		now := first && name == "/prompts/1a-x.md"
		if now {
			first = false
		}
		server.mu.Unlock()
		if now {
			sftpQueueCopy(t, e, "1a-x.md")
			server.writing("/prompts/1a-x.md")
		}
	}
	server.mu.Unlock()
	var all []string
	for range 3 {
		ran, err := start()
		var failed *startError
		if err != nil && (!errors.As(err, &failed) || !failed.Busy && failed.Reason != "nothing") {
			t.Fatal(err)
		}
		all = append(all, ran...)
		if len(all) > 0 {
			server.onLook(nil)
		}
	}
	if slices.Sort(all); !slices.Equal(all, []string{"other", "the text"}) {
		t.Fatalf("the runs have %q", all)
	}
	server.wantFiles(t)
}

// Only a saved run of an SFTP source needs more time at its end, since it reads
// every prompt again.
func TestSourceFinishTime(t *testing.T) {
	for _, test := range []struct {
		kind      string
		committed bool
		taken     int
		want      time.Duration
	}{
		{"sftp", true, 0, 5 * time.Second},
		{"sftp", true, 1, 5500 * time.Millisecond},
		{"sftp", true, 45, 27500 * time.Millisecond},
		{"sftp", true, maxSourcePrompts, 30 * time.Second},
		{"sftp", false, 45, 5 * time.Second},
		{"folder", true, 45, 5 * time.Second},
	} {
		if got := finishTime(test.kind, test.committed, test.taken); got != test.want {
			t.Errorf("finishTime(%s, %v, %d) = %s, want %s", test.kind, test.committed, test.taken, got, test.want)
		}
	}
}
