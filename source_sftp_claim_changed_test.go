package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// upload writes into a file as an upload does that was open before its prompt
// was claimed. The claim is 20 seconds old and the text 10, so the order of the
// two times is clear.
func (s *sftpClaimServer) upload(t *testing.T, claim, text string) {
	t.Helper()
	s.do(t, func(conn *sftpConn) { sftpTestPut(t, conn, claim, text) })
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setTime(claim, time.Now().Add(-10*time.Second))
	s.setTime(claim[:strings.LastIndex(claim, "/")], time.Now().Add(-20*time.Second))
}

// The upload of a prompt stalled, a start took what was there, and then the rest
// came through the open file. No Finish looked at it. What came never ran.
func TestSFTPClaimThatChangedIsKeptAtBegin(t *testing.T) {
	ctx := context.Background()
	const aside = "/prompts/.nightagent/replaced/night/1a-one.md"
	claim := sftpClaimPath("one", "night", "drop", "1a-one.md")
	ran := sftpClaimRan("next", "one", "night", "1a-one.md", "1b-two.md")
	t.Run("without a Finish", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1", "1b-two.md", "2")
		sftpClaimStart(t, server.source(t, nil), "night", "one")
		server.upload(t, claim, "the whole text")
		_, err := server.source(t, nil).Begin(ctx, ran)
		must(t, err)
		server.wantFiles(t, aside+"=the whole text")
	})
	t.Run("after a Finish that could not give it back", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1", "1b-two.md", "2")
		src := server.source(t, nil)
		lease, entries := sftpClaimStart(t, src, "night", "one")
		server.upload(t, claim, "the whole text")
		server.hook(func(method, _, _ string) error {
			if method == "Rename" {
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		}, nil)
		left := src.Finish(ctx, lease, true, entries)
		if len(left) != 2 || left[0].Name != "1a-one.md" || left[0].Why != "not_removed" || !errors.Is(left[0].Err, os.ErrPermission) || left[1].Why != "not_removed" {
			t.Fatalf("Finish left %+v", left)
		}
		if _, err := src.Begin(ctx, ran); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("Begin = %v, want the refusal: a new text must not wait unseen", err)
		}
		server.hook(nil, nil)
		_, err := src.Begin(ctx, ran)
		must(t, err)
		server.wantFiles(t, aside+"=the whole text")
	})
	t.Run("in the second of the claim", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1")
		sftpClaimStart(t, server.source(t, nil), "night", "one")
		server.upload(t, claim, "the whole text")
		server.mu.Lock()
		second := time.Now().Truncate(time.Second)
		server.setTime(claim, second)
		server.setTime(claim[:strings.LastIndex(claim, "/")], second.Add(time.Second/2))
		server.mu.Unlock()
		_, err := server.source(t, nil).Begin(ctx, ran)
		must(t, err)
		server.wantFiles(t, aside+"=the whole text")
	})
}

// A prompt ran when its text did, whatever its time says.
func TestSFTPClaimFinishComparesTheText(t *testing.T) {
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", "1a-one.md")
	start := func(t *testing.T) (*sftpClaimServer, *sftpSource, sourceLease, []sourceEntry) {
		t.Helper()
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "old text")
		src := server.source(t, nil)
		lease, entries := sftpClaimStart(t, src, "night", "one")
		return server, src, lease, entries
	}
	t.Run("only the time changed", func(t *testing.T) {
		server, src, lease, entries := start(t)
		server.do(t, func(conn *sftpConn) { must(t, conn.Chtimes(claim, time.Now(), time.Now().Add(-48*time.Hour))) })
		if left := src.Finish(ctx, lease, true, entries); len(left) != 0 {
			t.Fatalf("Finish left %+v", left)
		}
		server.wantFiles(t)
	})
	t.Run("another text of the same size", func(t *testing.T) {
		server, src, lease, entries := start(t)
		server.upload(t, claim, "new text")
		if left := src.Finish(ctx, lease, true, entries); len(left) != 1 || left[0].Why != "changed" || !errors.Is(left[0].Err, errTakenChanged) {
			t.Fatalf("Finish left %+v", left)
		}
		server.wantFiles(t, "/prompts/1a-one.md=new text")
	})
	// The engine can pass an entry without a digest. The claim read the file, so
	// the lease knows what ran.
	for text, want := range map[string]string{"old text": "", "new text": "changed"} {
		t.Run("without a digest in the entry, now "+text, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", "old text")
			src := server.source(t, nil)
			lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
			must(t, err)
			entries := sftpClaimRead(t, src)
			entries[0].Digest = ""
			if lost, err := src.Claim(ctx, lease, entries); err != nil || len(lost) != 0 {
				t.Fatalf("Claim lost %+v, %v", lost, err)
			}
			server.upload(t, claim, text)
			left := src.Finish(ctx, lease, true, entries)
			if want == "" {
				if len(left) != 0 {
					t.Fatalf("Finish left %+v", left)
				}
				server.wantFiles(t)
				return
			}
			if len(left) != 1 || left[0].Why != want {
				t.Fatalf("Finish left %+v", left)
			}
			server.wantFiles(t, "/prompts/1a-one.md="+text)
		})
	}
	t.Run("the text cannot be read", func(t *testing.T) {
		server, src, lease, entries := start(t)
		server.upload(t, claim, "new text")
		server.onLook(func(method, _ string) error {
			if method == "Open" {
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		})
		left := src.Finish(ctx, lease, true, entries)
		server.onLook(nil)
		if len(left) != 1 || left[0].Why != "changed" || !errors.Is(left[0].Err, errTakenChanged) || !errors.Is(left[0].Err, os.ErrPermission) {
			t.Fatalf("Finish left %+v", left)
		}
		server.wantFiles(t, "/prompts/.nightagent/replaced/night/1a-one.md=new text")
	})
}

// The rename of a claim was sent, its answer was lost, and the server is gone.
// Nobody knows whether the prompt is claimed, and Finish says so.
func TestSFTPClaimFinishNamesAnUnknownClaim(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1", "1b-other.md", "other", "2b-last.md", "last")
	src := server.source(t, nil)
	lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
	must(t, err)
	entries := sftpClaimRead(t, src)
	if lost, err := src.Claim(ctx, lease, entries[1:2]); err != nil || len(lost) != 0 {
		t.Fatalf("Claim lost %+v, %v", lost, err)
	}
	if left := src.releasePart(ctx, lease, entries[1:2]); len(left) != 0 { // Its outcome is known.
		t.Fatalf("releasePart left %+v", left)
	}
	server.hook(nil, func(method, _, _ string) error {
		if method == "PosixRename" {
			server.Drop()
		}
		return nil
	})
	if _, err := src.Claim(ctx, lease, entries[:1]); err == nil {
		t.Fatal("Claim worked without its answer")
	}
	server.hook(nil, nil)
	server.RefuseConnFrom.Store(1)
	server.Drop()
	for range 2 { // It says the same when it is asked again.
		left := src.Finish(ctx, lease, false, nil)
		if len(left) != 1 || left[0].Name != "1a-one.md" || left[0].Why != "claim_unknown" || left[0].Err == nil {
			t.Fatalf("Finish left %+v", left)
		}
	}
	if left := src.Finish(ctx, lease, false, entries[:1]); len(left) != 1 || left[0].Why != "claim_kept" {
		t.Fatalf("Finish left %+v, want the prompt once", left)
	}
	server.RefuseConnFrom.Store(0)
}

// A server that stops between the two steps of a plain rename leaves both names.
func TestSFTPClaimBeginWithBothNames(t *testing.T) {
	ctx := context.Background()
	const aside = "/prompts/.nightagent/replaced/night"
	claim := sftpClaimPath("one", "night", "drop", "1a-one.md")
	both := func(t *testing.T) *sftpClaimServer {
		t.Helper()
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1")
		sftpClaimStart(t, server.source(t, nil), "night", "one")
		server.do(t, func(conn *sftpConn) { must(t, conn.Link(claim, "/prompts/1a-one.md")) })
		return server
	}
	t.Run("in the folder and in the claim", func(t *testing.T) {
		server := both(t)
		src := server.source(t, nil)
		_, err := src.Begin(ctx, sourceStart{Token: "next", Instance: "one"})
		must(t, err)
		server.wantFiles(t, "/prompts/1a-one.md=1", aside+"/1a-one.md=1")
		sftpClaimWantList(t, src, "1a-one.md")
	})
	t.Run("also in replaced", func(t *testing.T) {
		server := both(t)
		server.do(t, func(conn *sftpConn) {
			must(t, conn.MkdirAll(aside))
			must(t, conn.Link(claim, aside+"/1a-one.md"))
		})
		src := server.source(t, nil)
		_, err := src.Begin(ctx, sourceStart{Token: "next", Instance: "one"})
		must(t, err)
		server.wantFiles(t, "/prompts/1a-one.md=1", aside+"/1a-one.md=1", aside+"-2/1a-one.md=1")
	})
	t.Run("no name is free", func(t *testing.T) {
		server := both(t)
		server.do(t, func(conn *sftpConn) {
			for _, more := range []string{"", "-2", "-3", "-4", "-5", "-6", "-7", "-8", "-9", "-10"} {
				must(t, conn.MkdirAll(aside+more))
				sftpTestPut(t, conn, aside+more+"/1a-one.md", "kept")
			}
		})
		before := server.files(t, "/prompts")
		_, err := server.source(t, nil).Begin(ctx, sourceStart{Token: "next", Instance: "one"})
		if !errors.Is(err, os.ErrExist) {
			t.Fatalf("Begin = %v, want the taken name", err)
		}
		server.wantFiles(t, before...)
	})
}

// What Begin sets aside never runs by itself, so the Finish of that start names
// it, with the folder that has it. It does so without a claim of its own too.
func TestSFTPClaimSetAsideAtBeginIsReported(t *testing.T) {
	ctx := context.Background()
	for _, claims := range []bool{false, true} {
		t.Run(fmt.Sprintf("claims %t", claims), func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", "1", "1b-two.md", "old", "1c-three.md", "3")
			sftpClaimStart(t, server.source(t, nil), "night", "one")
			server.upload(t, sftpClaimPath("one", "night", "drop", "1a-one.md"), "the whole text")
			server.put(t, "1b-two.md", "new")
			server.do(t, func(conn *sftpConn) {
				must(t, conn.MkdirAll("/prompts/.nightagent/replaced/night"))
				sftpTestPut(t, conn, "/prompts/.nightagent/replaced/night/1b-two.md", "older")
			})
			src := server.source(t, nil)
			lease, err := src.Begin(ctx, sftpClaimRan("next", "one", "night", "1a-one.md"))
			must(t, err)
			var entries []sourceEntry
			if claims {
				entries = sftpClaimRead(t, src)
				if lost, err := src.Claim(ctx, lease, entries); err != nil || len(lost) != 0 {
					t.Fatalf("Claim lost %+v, %v", lost, err)
				}
			}
			left := src.Finish(ctx, lease, true, entries)
			if len(left) != 2 {
				t.Fatalf("Finish left %+v, want the two that Begin set aside", left)
			}
			for i, want := range []struct{ name, folder string }{{"1a-one.md", ".nightagent/replaced/night"}, {"1b-two.md", ".nightagent/replaced/night-2"}} {
				if left[i].Name != want.name || left[i].Why != "set_aside" || left[i].Err == nil || !strings.HasSuffix(left[i].Err.Error(), want.folder) {
					t.Errorf("Finish left %+v, want %s in %s", left[i], want.name, want.folder)
				}
			}
		})
	}
}

// A server that got the password at the sign-in can list a file of that name.
func TestSFTPClaimErrorsHideANameWithThePassword(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	name := "1a-" + password + ".md"
	server.put(t, name, "1")
	src := server.source(t, func(config *sourceConfig) {
		config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
	})
	refuse := func(methods ...string) {
		server.hook(func(method, _, _ string) error {
			if slices.Contains(methods, method) {
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		}, nil)
	}
	hidden := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, os.ErrPermission) || sftpHolds(err.Error(), password) || !strings.Contains(err.Error(), "an entry") {
			t.Errorf("%s: %v", what, err)
		}
	}
	lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
	must(t, err)
	entries := sftpClaimRead(t, src)
	refuse("PosixRename", "Rename")
	_, err = src.Claim(ctx, lease, entries)
	hidden("Claim", err)
	refuse()
	lease, entries = sftpClaimStart(t, src, "later", "one")
	refuse("Rename", "Remove")
	for what, left := range map[string][]sourceLeft{
		"releasePart":     src.releasePart(ctx, lease, entries),
		"Finish, not run": src.Finish(ctx, lease, false, nil),
		"Finish, it ran":  src.Finish(ctx, lease, true, entries),
	} {
		if len(left) != 1 {
			t.Fatalf("%s left %+v", what, left)
		}
		hidden(what, left[0].Err)
	}
	_, err = src.Begin(ctx, sourceStart{Token: "next", Instance: "one"})
	hidden("Begin", err)
	refuse()
	server.upload(t, sftpClaimPath("one", "later", "drop", name), "2")
	server.onLook(func(method, _ string) error {
		if method == "Open" {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	})
	left := src.Finish(ctx, lease, true, entries)
	server.onLook(nil)
	if len(left) != 1 || left[0].Why != "changed" || !errors.Is(left[0].Err, os.ErrPermission) || sftpHolds(left[0].Err.Error(), password) {
		t.Errorf("Finish of an unreadable prompt left %+v", left)
	}
}

// A claim that could not be ended may be of a prompt that is not in the run. The
// record must not say that it will not run again.
func TestSourceLeftSaysWhatRunsAgain(t *testing.T) {
	for why, want := range map[string]string{
		"claim_kept":    "goes back and can run again",
		"claim_unknown": "goes back and can run again",
		"not_removed":   "will not run again",
		"changed":       "stays there",
		"set_aside":     "never runs by itself",
	} {
		seen := captureEvents(t)
		noteSourceLeft("run", map[string][]sourceLeft{"drop": {{Name: "1a-one.md", Why: why, Err: errors.New("refused")}}})
		seen.mu.Lock()
		if count := len(seen.records); count != 1 || !strings.Contains(seen.records[0].Message, want) {
			t.Errorf("%s: %d records, %+v, want %q", why, count, seen.records, want)
		}
		seen.mu.Unlock()
	}
}
