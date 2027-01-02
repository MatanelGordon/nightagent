package main

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

const sftpYoungName = "1a-x.md"

// sftpYoungCopied begins a start whose chain has a copy of a fresh prompt.
func sftpYoungCopied(t *testing.T, server *sftpClaimServer) (*sftpSource, sourceLease, []sourceEntry) {
	t.Helper()
	server.put(t, sftpYoungName, "the text")
	server.fresh(sftpYoungName)
	src, lease, entries := sftpQuietBegin(t, server)
	entries[0].Copied = true
	return src, lease, entries
}

// The time of the original changes in the read after its rename, so its text is
// not known. The copy runs all the same, so the original must not go back.
func TestSFTPYoungCopiedPromptThatChangesInTheReadStaysClaimed(t *testing.T) {
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", sftpYoungName)
	for _, test := range []struct {
		what      string
		committed bool
		late      string
		want      []string
	}{
		{"the run has the text", true, "", nil},
		{"the rest came later", true, "the text and the rest", []string{"/prompts/1a-x.md=the text and the rest"}},
		{"the start has no run", false, "", []string{"/prompts/1a-x.md=the text"}},
	} {
		t.Run(test.what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			src, lease, entries := sftpYoungCopied(t, server)
			changed := false
			server.onLook(func(method, name string) error {
				if method == "Read" && name == claim && !changed {
					changed = true
					server.setTime(claim, time.Now().Add(-20*time.Minute))
				}
				return nil
			})
			lost, err := src.Claim(ctx, lease, entries)
			server.onLook(nil)
			if err != nil || len(lost) != 0 || !changed {
				t.Fatalf("Claim lost %+v, %v (changed: %t)", lost, err, changed)
			}
			wantLeft(t, src.Finish(ctx, lease, test.committed, entries))
			if !test.committed {
				server.wantFiles(t, test.want...)
				return
			}
			server.wantFiles(t, claim+"=the text")
			if test.late != "" {
				server.upload(t, claim, test.late)
			}
			_, err = server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", "1a-x.md=the text"))
			must(t, err)
			server.wantFiles(t, test.want...)
		})
	}
}

// An upload can have a claimed file open whose text ran already. What it writes
// after a delete would be lost, so Begin leaves a file from just now alone. A
// time that says nothing about the age would keep it for ever.
func TestSFTPYoungClaimIsNotDeletedByBegin(t *testing.T) {
	quietFor(t, 30*time.Minute)
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", sftpYoungName)
	for _, test := range []struct {
		what  string
		shown time.Time
		stays bool
	}{
		{"from just now", time.Now().Add(-5 * time.Second), true},
		{"old", time.Now().Add(-time.Hour), false},
		{"in the future", time.Now().Add(48 * time.Hour), false},
		{"without a time", time.Unix(0, 0), false},
	} {
		t.Run(test.what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, sftpYoungName, "the text")
			sftpClaimStart(t, server.source(t, nil), "night", "one")
			server.showTime(claim, test.shown)
			src := server.source(t, nil)
			lease, err := src.Begin(ctx, sftpClaimRan("next", "one", "night", "1a-x.md=the text"))
			must(t, err)
			wantLeft(t, src.Finish(ctx, lease, false, nil))
			if !test.stays {
				server.wantFiles(t)
				return
			}
			server.wantFiles(t, claim+"=the text")
			server.showTime(claim, time.Now().Add(-time.Hour))
			_, err = server.source(t, nil).Begin(ctx, sftpClaimRan("third", "one", "night", "1a-x.md=the text"))
			must(t, err)
			server.wantFiles(t)
			_, err = server.source(t, nil).Begin(ctx, sourceStart{Token: "fourth", Instance: "one"})
			must(t, err)
			if names := server.names(t, "/prompts/.nightagent/claims/one"); len(names) != 1 {
				t.Errorf("the claims folder has %q, want no empty folder of a start", names)
			}
		})
	}
	t.Run("the clock is refused", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, sftpYoungName, "the text")
		sftpClaimStart(t, server.source(t, nil), "night", "one")
		server.hook(func(method, from, _ string) error {
			if method == "Mkdir" && path.Base(from) == "next.drop" {
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		}, nil)
		src := server.source(t, nil)
		lease, err := src.Begin(ctx, sftpClaimRan("next", "one", "night", "1a-x.md=the text"))
		server.hook(nil, nil)
		must(t, err)
		wantLeft(t, src.Finish(ctx, lease, false, nil), "1a-x.md claim_kept")
		server.wantFiles(t, claim+"=the text")
	})
}

// The original of a copy is looked at again after the quiet time, so it normally
// ends with its start. Whatever this second look meets, the start goes on.
func TestSFTPYoungCopiedPromptIsLookedAtAgain(t *testing.T) {
	claim := sftpClaimPath("one", "night", "drop", sftpYoungName)
	for _, test := range []struct {
		what string
		// meanwhile comes in the wait, when the start holds no connection.
		meanwhile func(t *testing.T, server *sftpClaimServer, cancel func())
		lost      string
		want      []string
	}{
		{"nothing changes", nil, "", nil},
		{"the rest comes", func(t *testing.T, server *sftpClaimServer, _ func()) {
			server.upload(t, claim, "the text and the rest")
		}, sftpYoungName, []string{"/prompts/1a-x.md=the text and the rest"}},
		{"only the time changes", func(_ *testing.T, server *sftpClaimServer, _ func()) {
			server.showTime(claim, time.Now().Add(5*time.Second))
		}, "", []string{claim + "=the text"}},
		{"the read is refused", func(_ *testing.T, server *sftpClaimServer, _ func()) {
			server.onLook(func(method, name string) error {
				if method == "Open" && name == claim {
					return sftp.ErrSSHFxPermissionDenied
				}
				return nil
			})
		}, "", []string{claim + "=the text"}},
		{"the connection ends", func(_ *testing.T, server *sftpClaimServer, _ func()) {
			server.onLook(func(method, name string) error {
				if method == "Open" && name == claim {
					server.Drop()
				}
				return nil
			})
		}, "", []string{claim + "=the text"}},
		{"the start is stopped", func(_ *testing.T, _ *sftpClaimServer, cancel func()) { cancel() }, "", []string{claim + "=the text"}},
	} {
		t.Run(test.what, func(t *testing.T) {
			quietFor(t, 1500*time.Millisecond)
			server := startSFTPClaimServer(t)
			src, lease, entries := sftpYoungCopied(t, server)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			moved := make(chan struct{})
			server.hook(nil, func(method, _, _ string) error {
				if method == "PosixRename" {
					server.before, server.after = nil, nil
					close(moved)
				}
				return nil
			})
			type result struct {
				lost []sourceEntry
				err  error
			}
			claimed := make(chan result, 1)
			go func() {
				lost, err := src.Claim(ctx, lease, entries)
				claimed <- result{lost, err}
			}()
			<-moved
			for src.PoolState().Write.InUse > 0 {
				time.Sleep(time.Millisecond)
			}
			if test.meanwhile != nil {
				test.meanwhile(t, server, cancel)
			}
			got := <-claimed
			server.onLook(nil)
			if names := sftpClaimNames(got.lost); got.err != nil || names != test.lost {
				t.Fatalf("Claim lost %q, %v, want %q", names, got.err, test.lost)
			}
			taken := entries
			if test.lost != "" {
				taken = nil
			}
			wantLeft(t, src.Finish(context.Background(), lease, true, taken))
			server.wantFiles(t, test.want...)
		})
	}
}

// The start ends in the wait, which is also for a fresh prompt. That one stays in
// the folder, and the original of the copy stays claimed.
func TestSFTPYoungCopiedPromptStaysClaimedWhenTheWaitEnds(t *testing.T) {
	quietFor(t, 20*time.Second)
	server := startSFTPClaimServer(t)
	server.put(t, sftpYoungName, "the text", "1b-new.md", "new")
	server.fresh(sftpYoungName)
	server.fresh("1b-new.md")
	src, lease, entries := sftpQuietBegin(t, server)
	for i := range entries {
		entries[i].Copied = entries[i].Name == sftpYoungName
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer time.AfterFunc(500*time.Millisecond, cancel).Stop()
	lost, err := src.Claim(ctx, lease, entries)
	if names := sftpClaimNames(lost); err != nil || names != "1b-new.md" {
		t.Fatalf("Claim lost %q, %v", names, err)
	}
	server.wantFiles(t, "/prompts/1b-new.md=new", sftpClaimPath("one", "night", "drop", sftpYoungName)+"=the text")
}

// Somebody saves another version between the read of a prompt and its claim. It
// goes back, and that is said like for every prompt that is being written.
func TestSFTPClaimOfAnotherVersionIsNotSilent(t *testing.T) {
	ctx := context.Background()
	for _, test := range []struct {
		what, other, left string
		all               bool // the start takes nothing
	}{
		{"the only chain", "", "", true},
		{"another chain is taken", "1b-other.md", "2a-two.md being_written,3a-three.md being_written", false},
	} {
		t.Run(test.what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", "1", "2a-two.md", "2", "3a-three.md", "3")
			if test.other != "" {
				server.put(t, test.other, "b")
			}
			src, lease, entries := sftpQuietBegin(t, server)
			server.put(t, "2a-two.md", "another text")
			lost, err := src.Claim(ctx, lease, entries)
			folder := []string{"/prompts/1a-one.md=1", "/prompts/2a-two.md=another text", "/prompts/3a-three.md=3"}
			if test.all {
				if !errors.Is(err, errSFTPBeingWritten) || !strings.Contains(err.Error(), "2a-two.md") {
					t.Fatalf("Claim lost %q, %v", sftpClaimNames(lost), err)
				}
				wantLeft(t, src.Finish(ctx, lease, false, nil))
				server.wantFiles(t, folder...)
				return
			}
			if names := sftpClaimNames(lost); err != nil || names != "2a-two.md 3a-three.md" {
				t.Fatalf("Claim lost %q, %v", names, err)
			}
			taken := slices.DeleteFunc(slices.Clone(entries), func(entry sourceEntry) bool { return entry.Name != test.other })
			wantLeft(t, src.Finish(ctx, lease, true, taken), strings.Split(test.left, ",")...)
			server.wantFiles(t, folder...)
		})
	}
}

// Begin sets an old prompt aside because a new one has its name, and the new one
// is from just now. Both are in the report.
func TestSFTPLeftPromptIsNotHiddenByASetAside(t *testing.T) {
	quietFor(t, 10*time.Second)
	server := startSFTPClaimServer(t)
	server.put(t, sftpYoungName, "old")
	sftpClaimStart(t, server.source(t, nil), "crashed", "one")
	server.put(t, sftpYoungName, "new", "1b-other.md", "b")
	server.fresh(sftpYoungName)
	src, lease, entries := sftpQuietBegin(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	lost, err := src.Claim(ctx, lease, entries)
	if names := sftpClaimNames(lost); err != nil || names != sftpYoungName {
		t.Fatalf("Claim lost %q, %v", names, err)
	}
	taken := slices.DeleteFunc(slices.Clone(entries), func(entry sourceEntry) bool { return entry.Name == sftpYoungName })
	wantLeft(t, src.Finish(context.Background(), lease, true, taken), "1a-x.md being_written", "1a-x.md set_aside")
}
