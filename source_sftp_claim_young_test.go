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
			left := src.Finish(ctx, lease, test.committed, entries)
			if !test.committed {
				wantLeft(t, left)
				server.wantFiles(t, test.want...)
				return
			}
			wantLeft(t, left, "1a-x.md claim_kept")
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
// time that says nothing about the age would keep it for ever, so the age of the
// run decides about that one.
func TestSFTPYoungClaimIsNotDeletedByBegin(t *testing.T) {
	restFor(t, 30*time.Minute)
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", sftpYoungName)
	for _, test := range []struct {
		what  string
		shown time.Time
		ran   time.Duration // the age of the run
		stays bool
	}{
		{"from just now", time.Now().Add(-5 * time.Second), time.Hour, true},
		{"old", time.Now().Add(-time.Hour), 0, false},
		{"in the future", time.Now().Add(48 * time.Hour), time.Hour, false},
		{"in the future, and the run is new", time.Now().Add(48 * time.Hour), 0, true},
		{"without a time", time.Unix(0, 0), time.Hour, false},
	} {
		t.Run(test.what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, sftpYoungName, "the text")
			sftpClaimStart(t, server.source(t, nil), "night", "one")
			server.showTime(claim, test.shown)
			src := server.source(t, nil)
			lease, err := src.Begin(ctx, sftpClaimRanAt(test.ran, "next", "one", "night", "1a-x.md=the text"))
			must(t, err)
			wantLeft(t, src.Finish(ctx, lease, false, nil))
			if !test.stays {
				server.wantFiles(t)
				return
			}
			server.wantFiles(t, sftpMarkedFile+"=the text")
			server.showTime(sftpMarkedFile, time.Now().Add(-time.Hour))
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

// The original of a copy from just now is claimed without a wait, so an upload can
// still have it open when its start ends. Its text decides then as well.
func TestSFTPYoungCopiedPromptAtFinish(t *testing.T) {
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", sftpYoungName)
	onOpen := func(do func(server *sftpClaimServer) error) func(*testing.T, *sftpClaimServer) {
		return func(_ *testing.T, server *sftpClaimServer) {
			server.onLook(func(method, name string) error {
				if method == "Open" && name == claim {
					return do(server)
				}
				return nil
			})
		}
	}
	for _, test := range []struct {
		what      string
		meanwhile func(t *testing.T, server *sftpClaimServer)
		left      []string
		want      string
	}{
		{"nothing changes", func(*testing.T, *sftpClaimServer) {}, nil, sftpMarkedFile + "=the text"},
		{"the rest comes", func(t *testing.T, server *sftpClaimServer) {
			server.upload(t, claim, "the text and the rest")
		}, []string{"1a-x.md changed"}, "/prompts/1a-x.md=the text and the rest"},
		{"only the time changes", func(_ *testing.T, server *sftpClaimServer) {
			server.showTime(claim, time.Now().Add(5*time.Second))
		}, nil, sftpMarkedFile + "=the text"},
		{"the read is refused", onOpen(func(*sftpClaimServer) error { return sftp.ErrSSHFxPermissionDenied }),
			[]string{"1a-x.md changed"}, "/prompts/.nightagent/replaced/night/1a-x.md=the text"},
		{"the connection ends", onOpen(func(server *sftpClaimServer) error { server.Drop(); return nil }),
			[]string{"1a-x.md claim_kept"}, claim + "=the text"},
	} {
		t.Run(test.what, func(t *testing.T) {
			quietFor(t, 10*time.Second)
			restFor(t, 10*time.Minute)
			server := startSFTPClaimServer(t)
			src, lease, entries := sftpYoungCopied(t, server)
			began := time.Now()
			lost, err := src.Claim(ctx, lease, entries)
			if err != nil || len(lost) != 0 || time.Since(began) > 5*time.Second {
				t.Fatalf("Claim lost %+v, %v after %s", lost, err, time.Since(began))
			}
			test.meanwhile(t, server)
			left := src.Finish(ctx, lease, true, entries)
			server.onLook(nil)
			wantLeft(t, left, test.left...)
			server.wantFiles(t, test.want)
		})
	}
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
