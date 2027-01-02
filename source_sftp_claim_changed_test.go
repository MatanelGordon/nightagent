package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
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
// came through the open file. No Finish looked at it. What came never ran, so it
// goes back to the folder.
func TestSFTPClaimThatChangedIsKeptAtBegin(t *testing.T) {
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", "1a-one.md")
	ran := sftpClaimRan("next", "one", "night", "1a-one.md=1", "1b-two.md=2")
	t.Run("without a Finish", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1", "1b-two.md", "2")
		sftpClaimStart(t, server.source(t, nil), "night", "one")
		server.upload(t, claim, "the whole text")
		_, err := server.source(t, nil).Begin(ctx, ran)
		must(t, err)
		server.wantFiles(t, "/prompts/1a-one.md=the whole text")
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
		if len(left) != 1 || left[0].Name != "1a-one.md" || left[0].Why != "claim_kept" || !errors.Is(left[0].Err, os.ErrPermission) {
			t.Fatalf("Finish left %+v", left)
		}
		if _, err := src.Begin(ctx, ran); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("Begin = %v, want the refusal: a new text must not wait unseen", err)
		}
		server.hook(nil, nil)
		_, err := src.Begin(ctx, ran)
		must(t, err)
		server.wantFiles(t, "/prompts/1a-one.md=the whole text")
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
		server.wantFiles(t, "/prompts/1a-one.md=the whole text")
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

// It can also name a claim folder so. The errors name the folder that a claim is
// in, and the list names it for a held prompt.
func TestSFTPClaimErrorsHideAFolderWithThePassword(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	src := server.source(t, func(config *sourceConfig) {
		config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
	})
	folder := path.Dir(sftpClaimPath("one", password, "drop", "1a-one.md"))
	other := path.Dir(sftpClaimPath(password, "night", "drop", "1c-three.md"))
	server.do(t, func(conn *sftpConn) {
		must(t, conn.MkdirAll(folder))
		must(t, conn.MkdirAll(other))
		sftpTestPut(t, conn, folder+"/1a-one.md", "1")
		sftpTestPut(t, conn, folder+"/1b-two.md", "2")
		sftpTestPut(t, conn, other+"/1c-three.md", "3")
		sftpTestPut(t, conn, "/prompts/"+password, "a file")
	})
	hidden := func(what string, err, want error) {
		t.Helper()
		if !errors.Is(err, want) || sftpHolds(err.Error(), password) || !strings.Contains(err.Error(), "an entry") {
			t.Errorf("%s: %v", what, err)
		}
	}
	refuse := func(methods ...string) {
		no := func(method, name string) error {
			if slices.Contains(methods, method) && strings.Contains(name, password) {
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		}
		server.hook(func(method, from, _ string) error { return no(method, from) }, nil)
		server.onLook(no)
	}
	listed, err := src.List(ctx)
	must(t, err)
	held := 0
	for _, entry := range listed {
		if entry.Held {
			held++
			if sftpHolds(entry.HeldBy, password) || !strings.HasSuffix(entry.HeldBy, "claim /prompts/.nightagent/claims/an entry") {
				t.Errorf("%s is held by %q", entry.Name, entry.HeldBy)
			}
		}
	}
	if held != 3 {
		t.Errorf("%d prompts are held, want 3", held)
	}
	for what, method := range map[string]string{"Begin, no move": "Rename", "Begin, no look": "Lstat", "Begin, no listing": "List"} {
		refuse(method)
		_, err := src.Begin(ctx, sourceStart{Token: "next", Instance: "one"})
		hidden(what, err, os.ErrPermission)
	}
	refuse() // the last one, which the order of the map decides
	must(t, src.withWrite(ctx, func(conn *sftpConn) error {
		ends := func(fate sftpClaimFate) []sourceLeft {
			all := func(string) bool { return true }
			_, left, err := src.settleFolder(conn, password, folder, all, func(os.FileInfo) sftpClaimFate { return fate })
			must(t, err)
			if len(left) != 2 {
				t.Fatalf("settleFolder left %+v", left)
			}
			return left
		}
		// Both get one time, which makes them one version. The time of the upload
		// itself would not do: it has parts of a second, which Chtimes cannot send.
		written := time.Now().Add(-time.Hour).Truncate(time.Second)
		must(t, conn.Chtimes(folder+"/1a-one.md", written, written))
		must(t, conn.Chtimes(folder+"/1b-two.md", written, written))
		file, err := conn.Lstat(folder + "/1a-one.md")
		must(t, err)
		refuse("Remove")
		for _, item := range ends(sftpClaimFate{end: claimDelete, version: sftpVersion(file)}) {
			hidden("no removal", item.Err, os.ErrPermission)
		}
		hidden("changed", ends(sftpClaimFate{end: claimDelete, version: "another"})[0].Err, errSFTPClaimChanged)
		refuse("Rename")
		for _, item := range ends(sftpClaimFate{end: claimAside}) {
			hidden("no move", item.Err, os.ErrPermission)
		}
		refuse()
		_, err = sftpLookFolders(conn, "/prompts", password)
		hidden("a file", err, errSFTPNotFolder)
		return nil
	}))
	many := make(sftpHostileInfos, sftpMaxEntries+1)
	for i := range many {
		many[i] = sftpHostileInfo{name: fmt.Sprint(i), mode: 0o600}
	}
	server.answerListing(func(name string) sftp.ListerAt {
		if name == folder {
			return many
		}
		return nil
	})
	_, err = src.Begin(ctx, sourceStart{Token: "next", Instance: "one"})
	hidden("Begin, too many", err, errSFTPManyClaims)
	server.answerListing(nil)
	// The password can be a part of a real token, so the claim is settled.
	_, err = src.Begin(ctx, sourceStart{Token: "next", Instance: "one"})
	must(t, err)
	if files := server.files(t, "/prompts"); !slices.Contains(files, "/prompts/1a-one.md=1") || !slices.Contains(files, "/prompts/1b-two.md=2") {
		t.Errorf("the claims are not settled: %d files", len(files))
	}
}

// What Begin set aside goes into an event, with its name and its folder.
func TestSFTPClaimSetAsideReportHidesThePassword(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	secret := "1a-" + password + ".md"
	server.put(t, secret, "new", "1b-two.md", "new")
	server.do(t, func(conn *sftpConn) {
		for _, claim := range []string{sftpClaimPath("one", "night", "drop", secret), sftpClaimPath("one", password, "drop", "1b-two.md")} {
			must(t, conn.MkdirAll(path.Dir(claim)))
			sftpTestPut(t, conn, claim, "old")
		}
	})
	src := server.source(t, func(config *sourceConfig) {
		config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
	})
	lease, err := src.Begin(ctx, sourceStart{Token: "next", Instance: "one"})
	must(t, err)
	left := src.Finish(ctx, lease, true, nil)
	found := map[string]string{}
	for _, item := range left {
		if item.Why != "set_aside" || item.Err == nil {
			t.Fatalf("Finish left %+v", item)
		}
		_, found[item.Name], _ = strings.Cut(item.Err.Error(), " is kept in ")
	}
	want := map[string]string{"an entry": ".nightagent/replaced/night", "1b-two.md": ".nightagent/replaced/an entry"}
	if !maps.Equal(found, want) {
		t.Errorf("Finish reports %q, want %q", found, want)
	}
	seen := captureEvents(t)
	noteSourceLeft("run", map[string][]sourceLeft{"drop": left})
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if len(seen.records) != 2 {
		t.Errorf("%d events, want 2", len(seen.records))
	}
	for _, event := range seen.records {
		if text := fmt.Sprint(event.Message, event.Data); sftpHolds(text, password) {
			t.Errorf("the event holds the password: %s", text)
		}
	}
}

// What Finish could not end goes into an event too, whatever made it fail. The
// name is hidden only there: what becomes of a claim goes by the real one.
func TestSFTPClaimLeftReportsHideThePassword(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	src := server.source(t, func(config *sourceConfig) {
		config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
	})
	secret := "1b-" + password + ".md"
	refuse := func(methods ...string) {
		no := func(method, name string) error {
			if slices.Contains(methods, method) && strings.Contains(name, "/claims/") {
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		}
		server.hook(func(method, from, _ string) error { return no(method, from) }, nil)
		server.onLook(no)
	}
	seen := captureEvents(t)
	check := func(what string, left []sourceLeft, want map[string]string) {
		t.Helper()
		found := map[string]string{}
		for _, item := range left {
			found[item.Name] = item.Why
			if item.Err == nil || sftpHolds(item.Err.Error(), password) {
				t.Errorf("%s: the error of a report: %v", what, item.Err)
			}
		}
		if len(left) != len(want) || !maps.Equal(found, want) {
			t.Errorf("%s: Finish reports %q, want %q", what, found, want)
		}
		seen.mu.Lock()
		before := len(seen.records)
		seen.mu.Unlock()
		noteSourceLeft("run", map[string][]sourceLeft{"drop": left})
		seen.mu.Lock()
		defer seen.mu.Unlock()
		if len(seen.records) != before+len(want) {
			t.Errorf("%s: %d events, want %d", what, len(seen.records)-before, len(want))
		}
		for _, event := range seen.records[before:] {
			if text := fmt.Sprint(event.Message, event.Data); sftpHolds(text, password) {
				t.Errorf("%s: the event holds the password: %s", what, text)
			}
		}
	}

	// The server adds a file to the claim folder that no start claimed.
	server.put(t, "1a-one.md", "1")
	lease, entries := sftpClaimStart(t, src, "night", "one")
	server.do(t, func(conn *sftpConn) { sftpTestPut(t, conn, sftpClaimPath("one", "night", "drop", secret), "x") })
	refuse("Rename", "Remove")
	check("a file of the server", src.Finish(ctx, lease, true, entries), map[string]string{"1a-one.md": "not_removed", "an entry": "claim_kept"})
	refuse()
	_, err := src.Begin(ctx, sourceStart{Token: "between", Instance: "one"}) // gives both back
	must(t, err)

	// The run itself has a prompt of that name.
	lease, entries = sftpClaimStart(t, src, "later", "one")
	refuse("List")
	check("nothing is known", src.Finish(ctx, lease, true, entries), map[string]string{"1a-one.md": "not_removed", "an entry": "not_removed"})
	check("an unknown claim", src.Finish(ctx, lease, false, nil), map[string]string{"1a-one.md": "claim_unknown", "an entry": "claim_unknown"})
	refuse()
	server.upload(t, sftpClaimPath("one", "later", "drop", secret), "another text")
	refuse("Rename")
	check("changed and stuck", src.Finish(ctx, lease, true, entries), map[string]string{"an entry": "claim_kept"})
	refuse()
	check("changed", src.Finish(ctx, lease, true, entries), map[string]string{"an entry": "changed"})
	server.wantFiles(t, "/prompts/"+secret+"=another text")
}

// The time of the call can end while the text of a claimed prompt is read.
func TestSFTPClaimLateReadHidesThePassword(t *testing.T) {
	server := startSFTPClaimServer(t)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	name := "1a-" + password + ".md"
	server.put(t, name, "1")
	src := server.source(t, func(config *sourceConfig) {
		config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server.onLook(func(method, _ string) error {
		if method == "Open" {
			cancel()
			return sftp.ErrSSHFxFailure // so the read never wins against the end of the time
		}
		return nil
	})
	var late error
	_ = src.withWrite(ctx, func(conn *sftpConn) error {
		fate := sftpTextFate(conn, "/prompts", name, []string{"other"}, func(time.Time) (bool, error) { return true, nil })
		if late = fate.err; fate.end != claimStays {
			t.Errorf("the file ends as %d, want it to stay", fate.end)
		}
		return late
	})
	if !errors.Is(late, errSFTPLate) || sftpHolds(late.Error(), password) {
		t.Errorf("sftpTextFate = %v", late)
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
		"being_written": "the next start takes it",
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
