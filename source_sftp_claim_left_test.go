package main

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// wantLeft checks the reports of a Finish, each as "name why".
func wantLeft(t *testing.T, left []sourceLeft, want ...string) {
	t.Helper()
	got := []string{}
	for _, item := range left {
		got = append(got, item.Name+" "+item.Why)
		if item.Err == nil {
			t.Errorf("the report of %s has no error", item.Name)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("Finish reports %q, want %q: %+v", got, want, left)
	}
}

// The start watches a fresh prompt and then cannot claim it. Those that it has
// run, and the fresh one goes back, whatever became of its rename.
func TestSFTPClaimWatchedPartFailsAlone(t *testing.T) {
	quietFor(t, 200*time.Millisecond)
	const claimed = 1500 * time.Millisecond
	begin := func(t *testing.T, server *sftpClaimServer, change func(*sourceConfig)) (*sftpSource, sourceLease, []sourceEntry) {
		t.Helper()
		server.put(t, "1a-old.md", "old", "1b-new.md", "new")
		server.fresh("1b-new.md")
		src := server.source(t, change)
		lease, err := src.Begin(context.Background(), sourceStart{Token: "night", Instance: "one"})
		must(t, err)
		return src, lease, sftpClaimRead(t, src)
	}
	check := func(t *testing.T, server *sftpClaimServer, src *sftpSource, lease sourceLease, entries []sourceEntry, crash bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), claimed)
		defer cancel()
		lost, err := src.Claim(ctx, lease, entries)
		server.hook(nil, nil)
		if names := sftpClaimNames(lost); err != nil || names != "1b-new.md" {
			t.Fatalf("Claim lost %q, %v", names, err)
		}
		if crash {
			_, err = server.source(t, nil).Begin(context.Background(), sftpClaimRan("next", "one", "night", "1a-old.md=old"))
			must(t, err)
		} else {
			wantLeft(t, src.Finish(context.Background(), lease, true, entries[:1]), "1b-new.md being_written")
		}
		server.wantFiles(t, "/prompts/1b-new.md=new")
	}
	for what, fail := range map[string]func(server *sftpClaimServer) error{
		"the connection ends": func(server *sftpClaimServer) error { server.Drop(); return nil },
		"the time ends":       func(*sftpClaimServer) error { time.Sleep(claimed); return nil },
		"it is refused":       func(*sftpClaimServer) error { return sftp.ErrSSHFxPermissionDenied },
	} {
		for _, done := range []bool{false, true} {
			for _, crash := range []bool{false, true} {
				name := what + map[bool]string{false: " before the rename", true: " after the rename"}[done] + map[bool]string{true: ", and a crash"}[crash]
				t.Run(name, func(t *testing.T) {
					if done && what == "it is refused" {
						t.Skip("a refused rename is not done")
					}
					server := startSFTPClaimServer(t)
					src, lease, entries := begin(t, server, nil)
					at := func(method, from, _ string) error {
						if method == "PosixRename" && strings.HasSuffix(from, "1b-new.md") {
							return fail(server)
						}
						return nil
					}
					if done {
						server.hook(nil, at)
					} else {
						server.hook(at, nil)
					}
					check(t, server, src, lease, entries, crash)
				})
			}
		}
	}
	// The connection after the wait can be to another server behind the address.
	t.Run("the next connection has no atomic rename", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		src, lease, entries := begin(t, server, func(config *sourceConfig) { config.Fields["claim_mode"] = "atomic" })
		t.Cleanup(func() {
			must(t, sftp.SetSFTPExtensions("hardlink@openssh.com", "posix-rename@openssh.com", "statvfs@openssh.com"))
		})
		server.hook(nil, func(method, from, _ string) error {
			if method == "PosixRename" {
				must(t, sftp.SetSFTPExtensions("hardlink@openssh.com"))
				go func() { // The connection ends in the wait, when nobody uses it.
					for src.PoolState().Write.InUse > 0 {
						time.Sleep(time.Millisecond)
					}
					server.Drop()
				}()
			}
			return nil
		})
		check(t, server, src, lease, entries, false)
	})
}

// A start that takes nothing, because its prompt is from just now, must come
// again soon. Without an error the working hours would count as started.
func TestSFTPQuietLeftPromptIsNotSilent(t *testing.T) {
	quietFor(t, 10*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	t.Run("nothing is taken", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1", "2a-two.md", "2")
		server.fresh("2a-two.md")
		src, lease, entries := sftpQuietBegin(t, server)
		_, err := src.Claim(ctx, lease, entries)
		if !errors.Is(err, errSFTPBeingWritten) || !strings.Contains(err.Error(), "2a-two.md") || sourceUseCounts(err) {
			t.Fatalf("Claim = %v", err)
		}
		server.wantFiles(t, "/prompts/1a-one.md=1", "/prompts/2a-two.md=2")
	})
	t.Run("the name holds the password", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		password := sftpTestPassword(t)
		server.SetPassword(password)
		name := "1a-" + password + ".md"
		server.put(t, name, "1")
		server.fresh(name)
		src := server.source(t, func(config *sourceConfig) {
			config.Fields["auth"], config.Fields["password"], config.Fields["key_file"] = "password", password, ""
		})
		lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
		must(t, err)
		if _, err = src.Claim(ctx, lease, sftpClaimRead(t, src)); !errors.Is(err, errSFTPBeingWritten) || sftpHolds(err.Error(), password) {
			t.Fatalf("Claim = %v", err)
		}
	})
	t.Run("another NightAgent has it", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1")
		src, lease, entries := sftpQuietBegin(t, server)
		sftpClaimStart(t, server.source(t, nil), "early", "two")
		if lost, err := src.Claim(ctx, lease, entries); err != nil || len(lost) != 1 {
			t.Fatalf("Claim lost %+v, %v", lost, err)
		}
	})
	t.Run("another prompt is taken", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1", "2a-two.md", "2", "1b-old.md", "b")
		server.fresh("2a-two.md")
		src, lease, entries := sftpQuietBegin(t, server)
		lost, err := src.Claim(ctx, lease, entries)
		if names := sftpClaimNames(lost); err != nil || names != "1a-one.md 2a-two.md" {
			t.Fatalf("Claim lost %q, %v", names, err)
		}
		taken := slices.DeleteFunc(slices.Clone(entries), func(entry sourceEntry) bool { return entry.Name != "1b-old.md" })
		wantLeft(t, src.Finish(context.Background(), lease, true, taken), "1a-one.md being_written", "2a-two.md being_written")
		server.wantFiles(t, "/prompts/1a-one.md=1", "/prompts/2a-two.md=2")
	})
}

// SFTP has whole seconds: a prompt can be almost one second younger than it looks.
func TestSFTPQuietCountsWholeSeconds(t *testing.T) {
	quietFor(t, 10*time.Second)
	now := time.Unix(1_800_000_000, 0)
	for age, want := range map[time.Duration]bool{9 * time.Second: false, 10 * time.Second: false, 11 * time.Second: true, time.Hour: true, -time.Second: false} {
		if got := sftpIsQuiet(sourceEntry{Changed: now.Add(-age)}, now); got != want {
			t.Errorf("a prompt that looks %s old is quiet: %t, want %t", age, got, want)
		}
	}
}

// Somebody writes to a claimed file in the moment when it is read. That says
// nothing about its text, so it stays claimed until the next start, and the
// other files go on.
func TestSFTPClaimThatChangesInTheReadStays(t *testing.T) {
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", "1a-one.md")
	ran := sftpClaimRan("next", "one", "night", "1a-one.md=part", "1b-two.md=2")
	for what, read := range map[string]func(server *sftpClaimServer) error{
		"it is written to": func(server *sftpClaimServer) error {
			server.setTime(claim, time.Now().Add(time.Minute))
			return nil
		},
		"the server sends a part": func(*sftpClaimServer) error { return io.EOF },
	} {
		change := func(server *sftpClaimServer) {
			server.onLook(func(method, name string) error {
				if method == "Read" && name == claim {
					return read(server)
				}
				return nil
			})
		}
		check := func(t *testing.T, server *sftpClaimServer, left []sourceLeft) {
			t.Helper()
			server.onLook(nil)
			wantLeft(t, left, "1a-one.md claim_kept")
			if !errors.Is(left[0].Err, errSFTPReadChanged) {
				t.Errorf("the report says %v", left[0].Err)
			}
			server.wantFiles(t, claim+"=part")
			server.upload(t, claim, "the whole text")
			_, err := server.source(t, nil).Begin(ctx, ran)
			must(t, err)
			server.wantFiles(t, "/prompts/1a-one.md=the whole text")
		}
		t.Run(what+", Begin", func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", "part", "1b-two.md", "2")
			sftpClaimStart(t, server.source(t, nil), "night", "one")
			change(server)
			src := server.source(t, nil)
			lease, err := src.Begin(ctx, ran)
			must(t, err)
			check(t, server, src.Finish(ctx, lease, true, nil))
		})
		t.Run(what+", Finish", func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", "part", "1b-two.md", "2")
			src := server.source(t, nil)
			lease, entries := sftpClaimStart(t, src, "night", "one")
			server.showTime(claim, time.Now().Add(-time.Minute)) // so that the text decides
			change(server)
			check(t, server, src.Finish(ctx, lease, true, entries))
		})
	}
}

// A server that sends less than the size that it names did not send the prompt.
// The run has just that part, which must not stand for the whole file.
func TestSFTPClaimShortReadIsNoText(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "the complete prompt")
	sftpClaimStart(t, server.source(t, nil), "night", "one")
	short := func(method, _ string) error {
		if method == "Read" {
			return io.EOF
		}
		return nil
	}
	server.onLook(short)
	_, err := server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", "1a-one.md="))
	must(t, err)
	server.onLook(nil)
	server.wantFiles(t, sftpClaimPath("one", "night", "drop", "1a-one.md")+"=the complete prompt")
	server.put(t, "1b-two.md", "2")
	server.onLook(short)
	if _, _, err = server.source(t, nil).Read(ctx, sourceEntry{Name: "1b-two.md"}); !errors.Is(err, errSFTPReadChanged) {
		t.Errorf("Read = %v", err)
	}
}

// A server that refuses to say how a file is after the read gives its own error.
func TestSFTPReadKeepsTheErrorOfTheLastLook(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	looks := 0
	server.onLook(func(method, _ string) error {
		if method == "Lstat" {
			if looks++; looks == 2 {
				return sftp.ErrSSHFxPermissionDenied
			}
		}
		return nil
	})
	_, _, err := server.source(t, nil).Read(context.Background(), sourceEntry{Name: "1a-one.md"})
	if !errors.Is(err, os.ErrPermission) || errors.Is(err, errSFTPReadChanged) {
		t.Errorf("Read = %v", err)
	}
}
