package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// refuseClaimed makes the server refuse to read these prompts once they are
// claimed. The connection is well, and so is everything else.
func (s *sftpClaimServer) refuseClaimed(names ...string) {
	s.onLook(func(method, name string) error {
		if method == "Open" && strings.Contains(name, "/claims/") && slices.Contains(names, path.Base(name)) {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	})
}

// The copy of a prompt runs from the chain, and the server does not let the start
// read the original that it claimed. Back in the folder it would run again.
func TestSFTPClaimRefusedCopiedPromptStaysClaimed(t *testing.T) {
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", "1a-x.md")
	for what, refuse := range map[string]func(server *sftpClaimServer){
		"the open": func(server *sftpClaimServer) { server.refuseClaimed("1a-x.md") },
		"the look": func(server *sftpClaimServer) {
			server.onLook(func(method, name string) error {
				if method == "Lstat" && name == claim {
					return sftp.ErrSSHFxFailure
				}
				return nil
			})
		},
	} {
		for _, late := range []string{"", "another text"} {
			t.Run(what+" is refused, and then it has "+late, func(t *testing.T) {
				server := startSFTPClaimServer(t)
				server.put(t, "1a-x.md", "the text")
				src, lease, entries := sftpQuietBegin(t, server)
				entries[0].Copied = true
				refuse(server)
				lost, err := src.Claim(ctx, lease, entries)
				server.onLook(nil)
				if err != nil || len(lost) != 0 {
					t.Fatalf("Claim lost %q, %v", sftpClaimNames(lost), err)
				}
				wantLeft(t, src.Finish(ctx, lease, true, entries), "1a-x.md claim_kept")
				server.wantFiles(t, claim+"=the text")
				want := []string{}
				if late != "" {
					server.upload(t, claim, late)
					want = append(want, "/prompts/1a-x.md="+late)
				}
				_, err = server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", "1a-x.md=the text"))
				must(t, err)
				server.wantFiles(t, want...)
			})
		}
	}
	t.Run("its text runs once", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-x.md", "the text")
		begin := sftpCopiedStarts(t, server, "1a-x.md", 5*time.Second)
		server.refuseClaimed("1a-x.md")
		ran := begin()
		server.onLook(nil)
		if !slices.Equal(ran, []string{"the text"}) {
			t.Fatalf("the run has %q", ran)
		}
		if ran = begin(); len(ran) != 0 {
			t.Fatalf("the next run has %q", ran)
		}
		server.wantFiles(t)
	})
}

// The server lets a start move a prompt and not read it. The prompt goes back, and
// the start says so: in its report, or as its error when it took nothing else.
func TestSFTPClaimRefusedPromptIsNotSilent(t *testing.T) {
	ctx := context.Background()
	for _, waits := range []bool{false, true} {
		for _, other := range []string{"", "1b-other.md"} {
			t.Run(fmt.Sprintf("after the wait: %t, also taken: %q", waits, other), func(t *testing.T) {
				server := startSFTPClaimServer(t)
				server.put(t, "1a-one.md", "1", "2a-two.md", "2", "3a-three.md", "3")
				if other != "" {
					server.put(t, other, "b")
				}
				if waits {
					server.fresh("3a-three.md")
				}
				src, lease, entries := sftpQuietBegin(t, server)
				server.refuseClaimed("2a-two.md")
				lost, err := src.Claim(ctx, lease, entries)
				server.onLook(nil)
				folder := []string{"/prompts/1a-one.md=1", "/prompts/2a-two.md=2", "/prompts/3a-three.md=3"}
				if other == "" {
					wantRefused(t, err, "2a-two.md")
					wantLeft(t, src.Finish(ctx, lease, false, nil))
					server.wantFiles(t, folder...)
					return
				}
				if names := sftpClaimNames(lost); err != nil || names != "2a-two.md 3a-three.md" {
					t.Fatalf("Claim lost %q, %v", names, err)
				}
				left := src.Finish(ctx, lease, true, sftpOnly(entries, other))
				wantLeft(t, left, "2a-two.md read_refused", "3a-three.md read_refused")
				for _, item := range left {
					if !errors.Is(item.Err, os.ErrPermission) || !strings.Contains(item.Err.Error(), "2a-two.md") {
						t.Errorf("the report of %s says %v", item.Name, item.Err)
					}
				}
				server.wantFiles(t, folder...)
			})
		}
	}
}

// wantRefused checks the error of a claim that took nothing, because the server
// refused to read this prompt. It counts against the source.
func wantRefused(t *testing.T, err error, names ...string) {
	t.Helper()
	if !errors.Is(err, os.ErrPermission) || !sourceUseCounts(err) {
		t.Fatalf("Claim = %v, want the refusal as a failure of the source", err)
	}
	for _, name := range names {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("Claim = %v, want it to name %s", err, name)
		}
	}
}

// sftpOnly are the entries with this name.
func sftpOnly(entries []sourceEntry, name string) []sourceEntry {
	return slices.DeleteFunc(slices.Clone(entries), func(entry sourceEntry) bool { return entry.Name != name })
}

// One chain has a prompt that the server refuses to read, and another one that is
// still being written. Neither hides the other.
func TestSFTPClaimRefusedAndYoungPrompts(t *testing.T) {
	quietFor(t, 10*time.Second)
	begin := func(t *testing.T, more ...string) (*sftpClaimServer, *sftpSource, sourceLease, []sourceEntry, context.Context) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second) // never the quiet time
		t.Cleanup(cancel)
		server := startSFTPClaimServer(t)
		server.put(t, append([]string{"1a-one.md", "1", "1b-young.md", "b"}, more...)...)
		server.fresh("1b-young.md")
		src, lease, entries := sftpQuietBegin(t, server)
		server.refuseClaimed("1a-one.md")
		return server, src, lease, entries, ctx
	}
	t.Run("nothing is taken", func(t *testing.T) {
		server, src, lease, entries, ctx := begin(t)
		_, err := src.Claim(ctx, lease, entries)
		server.onLook(nil)
		wantRefused(t, err, "1a-one.md", "1b-young.md")
		server.wantFiles(t, "/prompts/1a-one.md=1", "/prompts/1b-young.md=b")
	})
	t.Run("another prompt is taken", func(t *testing.T) {
		server, src, lease, entries, ctx := begin(t, "1c-other.md", "c")
		lost, err := src.Claim(ctx, lease, entries)
		server.onLook(nil)
		if names := sftpClaimNames(lost); err != nil || names != "1a-one.md 1b-young.md" {
			t.Fatalf("Claim lost %q, %v", names, err)
		}
		wantLeft(t, src.Finish(context.Background(), lease, true, sftpOnly(entries, "1c-other.md")), "1a-one.md read_refused", "1b-young.md being_written")
		server.wantFiles(t, "/prompts/1a-one.md=1", "/prompts/1b-young.md=b")
	})
	t.Run("the claim after the wait fails", func(t *testing.T) {
		quietFor(t, 100*time.Millisecond)
		server, src, lease, entries, ctx := begin(t)
		server.hook(func(method, from, _ string) error {
			if method == "PosixRename" && path.Base(from) == "1b-young.md" {
				return sftp.ErrSSHFxFailure
			}
			return nil
		}, nil)
		_, err := src.Claim(ctx, lease, entries)
		server.hook(nil, nil)
		server.onLook(nil)
		wantRefused(t, err, "1a-one.md", "1b-young.md")
		server.wantFiles(t, "/prompts/1a-one.md=1", "/prompts/1b-young.md=b")
	})
}

// After the wait the server refuses to read one prompt, and then to move the next.
// Each has one report, and the one that was taken before runs.
func TestSFTPClaimRefusedPromptHasOneReport(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-old.md", "a", "1b-young.md", "b", "1c-young.md", "c")
	server.fresh("1b-young.md")
	server.fresh("1c-young.md")
	src, lease, entries := sftpQuietBegin(t, server)
	server.refuseClaimed("1b-young.md")
	server.hook(func(method, from, _ string) error {
		if method == "PosixRename" && path.Base(from) == "1c-young.md" {
			return sftp.ErrSSHFxFailure
		}
		return nil
	}, nil)
	lost, err := src.Claim(ctx, lease, entries)
	server.hook(nil, nil)
	server.onLook(nil)
	if names := sftpClaimNames(lost); err != nil || names != "1b-young.md 1c-young.md" {
		t.Fatalf("Claim lost %q, %v", names, err)
	}
	wantLeft(t, src.Finish(ctx, lease, true, sftpOnly(entries, "1a-old.md")), "1b-young.md read_refused", "1c-young.md being_written")
	server.wantFiles(t, "/prompts/1b-young.md=b", "/prompts/1c-young.md=c")
}

// Somebody puts a folder in the place of the original of a copy. No start settles
// a claimed folder, so it goes back at once. It cannot run from there.
func TestSFTPClaimRefusedCopiedFolderGoesBack(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-x.md", "the text")
	src, lease, entries := sftpQuietBegin(t, server)
	entries[0].Copied = true
	server.do(t, func(conn *sftpConn) {
		must(t, conn.Remove("/prompts/1a-x.md"))
		must(t, conn.Mkdir("/prompts/1a-x.md"))
	})
	if _, err := src.Claim(ctx, lease, entries); err == nil || !strings.Contains(err.Error(), "1a-x.md is not a regular file") {
		t.Errorf("Claim = %v, want it to name the folder", err)
	}
	src.Finish(ctx, lease, false, nil)
	if names := server.names(t, "/prompts"); !slices.Contains(names, "/prompts/1a-x.md/") {
		t.Errorf("the server has %q, want the folder in its place", names)
	}
}

// A new prompt gets the name while the refused one is claimed. That one cannot go
// back then, and the error says where it is.
func TestSFTPClaimRefusedPromptWithANewOneOfItsName(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "old")
	src, lease, entries := sftpQuietBegin(t, server)
	claim := sftpClaimPath("one", "night", "drop", "1a-one.md")
	server.mu.Lock()
	server.slow = func(name string) {
		if name == claim {
			server.put(t, "1a-one.md", "new")
		}
	}
	server.mu.Unlock()
	server.onLook(func(method, name string) error {
		if method == "Read" && name == claim {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	})
	_, err := src.Claim(context.Background(), lease, entries)
	server.onLook(nil)
	wantRefused(t, err, "1a-one.md", ".nightagent/replaced/night")
	if strings.Contains(err.Error(), "went back") {
		t.Errorf("Claim = %v, and it did not go back", err)
	}
	server.wantFiles(t, "/prompts/1a-one.md=new", "/prompts/.nightagent/replaced/night/1a-one.md=old")
}

// The name of a refused prompt can hold the password of the sign-in.
func TestSFTPClaimRefusedPromptHidesThePassword(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	password := sftpTestPassword(t)
	server.SetPassword(password)
	name := "1a-" + password + ".md"
	server.put(t, name, "1")
	src := server.source(t, func(config *sourceConfig) {
		config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
	})
	claim := func(token string) (sourceLease, []sourceEntry, error) {
		lease, err := src.Begin(ctx, sourceStart{Token: token, Instance: "one"})
		must(t, err)
		entries := sftpClaimRead(t, src)
		server.refuseClaimed(name)
		_, err = src.Claim(ctx, lease, entries)
		server.onLook(nil)
		return lease, entries, err
	}
	_, _, err := claim("night")
	wantRefused(t, err)
	if sftpHolds(err.Error(), password) {
		t.Errorf("the error holds the password: %v", err)
	}
	server.put(t, "1b-other.md", "b")
	lease, entries, err := claim("next")
	must(t, err)
	left := src.Finish(ctx, lease, true, sftpOnly(entries, "1b-other.md"))
	wantLeft(t, left, "an entry read_refused")
	if sftpHolds(left[0].Err.Error(), password) {
		t.Errorf("the report holds the password: %v", left[0].Err)
	}
}

// The record of a run must be true for a prompt that it did not take.
func TestSourceLeftSaysThatARefusedPromptWasNotTaken(t *testing.T) {
	seen := captureEvents(t)
	noteSourceLeft("run", map[string][]sourceLeft{"drop": {{Name: "1a-one.md", Why: "read_refused", Err: errors.New("refused")}}})
	seen.mu.Lock()
	defer seen.mu.Unlock()
	if len(seen.records) != 1 {
		t.Fatalf("%d records, want 1", len(seen.records))
	}
	message := seen.records[0].Message
	for _, want := range []string{"could not be read", "not taken", "the next start tries again"} {
		if !strings.Contains(message, want) {
			t.Errorf("the message is %q, want %q in it", message, want)
		}
	}
}
