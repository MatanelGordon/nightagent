package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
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
	t.Run("the working hours start again", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "1")
		server.fresh("1a-one.md")
		// One engine only: a second one on the same results folder breaks the set-up.
		s := quietSettings(t, func(c config) {
			c["folders"]["schedule_by_name"] = false
			c["schedule"]["days"] = []string{"Friday"}
			c["schedule"]["start"] = "17:00"
		})
		src := server.source(t, func(config *sourceConfig) { config.ScheduleByName = true })
		src.settings = s
		e := withSources(t, s, src)
		opened := friday(s, "17:00:01")
		got := captureEvents(t)
		chainTick(e, opened)
		if len(e.runs) != 0 || e.chain.failed.at.IsZero() {
			t.Fatalf("%d runs, and the start counts as done: %+v", len(e.runs), e.chain)
		}
		server.showTime("/prompts/1a-one.md", time.Now().Add(-time.Hour))
		chainTick(e, opened.Add(chainRetry))
		if len(e.runs) != 1 || len(e.runs[0].Steps) != 1 {
			t.Fatalf("%d runs after the next try: %+v", len(e.runs), got.named("run.not_started"))
		}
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

// One claimed file is so large for the link that it cannot be compared in the
// time of a start. It stays held, and the source goes on without it.
func TestSFTPClaimLargeLeftoverDoesNotBlock(t *testing.T) {
	server := startSFTPClaimServer(t)
	big, middle := strings.Repeat("b", 200<<10), strings.Repeat("m", 100<<10)
	server.put(t, "1a-big.md", big, "1b-middle.md", middle)
	sftpClaimStart(t, server.source(t, nil), "alpha", "one")
	// A start would settle the first claims, so this one is made by hand.
	server.do(t, func(conn *sftpConn) {
		must(t, conn.MkdirAll(path.Dir(sftpClaimPath("one", "zulu", "drop", "1c-small.md"))))
		sftpTestPut(t, conn, sftpClaimPath("one", "zulu", "drop", "1c-small.md"), "small")
	})
	server.showTime(sftpClaimPath("one", "zulu", "drop", "1c-small.md"), time.Now().Add(-time.Hour))
	server.put(t, "1d-next.md", "next")
	start := sftpClaimRan("next", "one", "alpha", "1a-big.md="+big, "1b-middle.md="+middle)
	small := sftpClaimRan("next", "one", "zulu", "1c-small.md=small")
	start.Committed["zulu"], start.Took["zulu"], start.Texts["zulu"] = true, small.Took["zulu"], small.Texts["zulu"]
	claim := sftpClaimPath("one", "alpha", "drop", "1a-big.md")
	over := make(chan struct{})
	t.Cleanup(func() { close(over) })
	server.mu.Lock()
	server.slow = func(name string) {
		if name == claim {
			<-over
		}
	}
	server.mu.Unlock()
	src := server.source(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	lease, err := src.Begin(ctx, start)
	must(t, err)
	server.mu.Lock()
	server.slow = nil
	server.mu.Unlock()
	listed := sftpClaimWantList(t, src, "1a-big.md* 1d-next.md")
	_, entry, err := src.Read(ctx, listed[1])
	must(t, err)
	if lost, err := src.Claim(ctx, lease, []sourceEntry{entry}); err != nil || len(lost) != 0 {
		t.Fatalf("Claim lost %+v, %v", lost, err)
	}
	wantLeft(t, src.Finish(context.Background(), lease, true, []sourceEntry{entry}), "1a-big.md claim_kept")
	if files := server.files(t, "/prompts"); len(files) != 1 || files[0] != claim+"="+big {
		t.Fatalf("the server has %d files", len(files))
	}
	_, err = server.source(t, nil).Begin(context.Background(), start)
	must(t, err)
	server.wantFiles(t)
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
