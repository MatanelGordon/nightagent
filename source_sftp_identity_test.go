package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

// What decides about a claimed file is its text, read at the end of the claim,
// and not its name, size or time (source_claim_end.go).

// swap gives a file another text and then exactly this time, as an uploader does
// that sets the time of its own file.
func (s *sftpClaimServer) swap(t *testing.T, name, text string, shown time.Time) {
	t.Helper()
	s.do(t, func(conn *sftpConn) { sftpTestPut(t, conn, name, text) })
	s.showTime(name, shown)
}

// sftpClaimRanAt is sftpClaimRan for a run that started so long ago.
func sftpClaimRanAt(ago time.Duration, token, instance, earlier string, prompts ...string) sourceStart {
	start := sftpClaimRan(token, instance, earlier, prompts...)
	start.Saved = map[string]time.Time{earlier: time.Now().Add(-ago)}
	return start
}

func TestSFTPIdentitySwapBeforeFinish(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, sftpYoungName, "old text")
	src := server.source(t, nil)
	lease, entries := sftpClaimStart(t, src, "night", "one")
	server.swap(t, sftpClaimPath("one", "night", "drop", sftpYoungName), "new text", entries[0].Changed)
	wantLeft(t, src.Finish(context.Background(), lease, true, entries), sftpYoungName+" changed")
	server.wantFiles(t, "/prompts/1a-x.md=new text")
}

// The time of the original changes between its read and its claim, which is no
// reason to leave it. A new text with the first time is not the one that ran.
func TestSFTPIdentitySwapOfACopiedOriginal(t *testing.T) {
	ctx := context.Background()
	server := startSFTPClaimServer(t)
	server.put(t, sftpYoungName, "old text")
	src, lease, entries := sftpQuietBegin(t, server)
	entries[0].Copied = true
	server.hook(func(method, from, _ string) error {
		if method == "PosixRename" {
			server.setTime(from, time.Now().Add(-30*time.Minute))
		}
		return nil
	}, nil)
	lost, err := src.Claim(ctx, lease, entries)
	server.hook(nil, nil)
	if err != nil || len(lost) != 0 {
		t.Fatalf("Claim lost %+v, %v", lost, err)
	}
	server.swap(t, sftpClaimPath("one", "night", "drop", sftpYoungName), "new text", entries[0].Changed)
	wantLeft(t, src.Finish(ctx, lease, true, entries), sftpYoungName+" changed")
	server.wantFiles(t, "/prompts/1a-x.md=new text")
}

func TestSFTPIdentitySwapAtBegin(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, sftpYoungName, "old text")
	_, entries := sftpClaimStart(t, server.source(t, nil), "night", "one")
	server.swap(t, sftpClaimPath("one", "night", "drop", sftpYoungName), "new text", entries[0].Changed)
	_, err := server.source(t, nil).Begin(context.Background(), sftpClaimRan("next", "one", "night", "1a-x.md=old text"))
	must(t, err)
	server.wantFiles(t, "/prompts/1a-x.md=new text")
}

// On a server that gives no times the version of a file is its size alone, so a
// swap of the same length shows nothing. Only the text tells it from the one that ran.
func TestSFTPIdentitySwapWithoutTimes(t *testing.T) {
	for _, end := range []string{"Finish", "Begin"} {
		t.Run(end, func(t *testing.T) {
			ctx, never := context.Background(), time.Unix(0, 0)
			server := startSFTPClaimServer(t)
			server.put(t, sftpYoungName, "old text")
			server.showTime("/prompts/"+sftpYoungName, never)
			src, lease, entries := sftpQuietBegin(t, server)
			entries[0].Copied = true
			if lost, err := src.Claim(ctx, lease, entries); err != nil || len(lost) != 0 {
				t.Fatalf("Claim lost %+v, %v", lost, err)
			}
			server.swap(t, sftpClaimPath("one", "night", "drop", sftpYoungName), "new text", never)
			if end == "Finish" {
				wantLeft(t, src.Finish(ctx, lease, true, entries), sftpYoungName+" changed")
			} else {
				_, err := server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", sftpYoungName+"=old text"))
				must(t, err)
			}
			server.wantFiles(t, "/prompts/"+sftpYoungName+"=new text")
		})
	}
}

// The engine could not read the original of a copy, so it has no digest. It is
// claimed all the same, because its copy runs, and the next Begin compares it.
func TestSFTPIdentityUnreadOriginalIsClaimed(t *testing.T) {
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", sftpYoungName)
	for _, test := range []struct{ text, want string }{
		{"the text", ""},
		{"another text", "/prompts/1a-x.md=another text"},
	} {
		t.Run(test.text, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, sftpYoungName, "the text")
			src, lease, entries := sftpQuietBegin(t, server)
			entries[0].Copied, entries[0].Digest = true, ""
			server.swap(t, "/prompts/"+sftpYoungName, test.text, time.Now().Add(-20*time.Minute))
			lost, err := src.Claim(ctx, lease, entries)
			if err != nil || len(lost) != 0 {
				t.Fatalf("Claim lost %+v, %v", lost, err)
			}
			wantLeft(t, src.Finish(ctx, lease, true, entries), "1a-x.md claim_kept")
			server.wantFiles(t, claim+"="+test.text)
			_, err = server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", "1a-x.md=the text"))
			must(t, err)
			if test.want == "" {
				server.wantFiles(t)
				return
			}
			server.wantFiles(t, test.want)
		})
	}
}

// An upload stalls for longer than the quiet time, and its first part runs. The
// file is kept, so the rest still arrives in it, and the whole text runs later.
func TestSFTPIdentityUploadStalled(t *testing.T) {
	ctx := context.Background()
	restFor(t, 10*time.Minute)
	server := startSFTPClaimServer(t)
	server.put(t, sftpYoungName, "a part")
	server.showTime("/prompts/"+sftpYoungName, time.Now().Add(-time.Minute))
	src := server.source(t, nil)
	lease, entries := sftpClaimStart(t, src, "night", "one")
	claim := sftpMarkedFile
	wantLeft(t, src.Finish(ctx, lease, true, entries))
	server.wantFiles(t, claim+"=a part")
	server.upload(t, claim, "a part and the rest")
	_, err := server.source(t, nil).Begin(ctx, sftpClaimRanAt(0, "next", "one", "night", "1a-x.md=a part"))
	must(t, err)
	server.wantFiles(t, "/prompts/1a-x.md=a part and the rest")
}

// A write can come after Begin asked for the time of the server. It is later than
// that time, which must not make the file one without a usable time.
func TestSFTPIdentityUploadLaterInBegin(t *testing.T) {
	ctx := context.Background()
	restFor(t, 10*time.Minute)
	server := startSFTPClaimServer(t)
	server.put(t, sftpYoungName, "1", "1b-y.md", "2")
	first, second := sftpClaimPath("one", "night", "drop", sftpYoungName), sftpClaimPath("one", "night", "drop", "1b-y.md")
	sftpClaimStart(t, server.source(t, nil), "night", "one")
	server.showTime(first, time.Now().Add(-time.Minute))
	server.onLook(func(method, name string) error {
		if method == "Read" && name == first {
			server.setTime(second, time.Now().Add(3*time.Second))
		}
		return nil
	})
	src := server.source(t, nil)
	lease, err := src.Begin(ctx, sftpClaimRanAt(0, "next", "one", "night", "1a-x.md=1", "1b-y.md=2"))
	server.onLook(nil)
	must(t, err)
	wantLeft(t, src.Finish(ctx, lease, false, nil))
	server.wantFiles(t, first+".ran=1", second+".ran=2")
}

// A time that says nothing would keep the file for ever, so the age of the run
// decides then. Without that age too, the file stays.
func TestSFTPIdentityUploadRested(t *testing.T) {
	ctx := context.Background()
	restFor(t, 10*time.Minute)
	claim := sftpClaimPath("one", "night", "drop", sftpYoungName)
	old := sftpClaimRanAt(11*time.Minute, "next", "one", "night", "1a-x.md=the text")
	for what, shown := range map[string]time.Time{"in the future": time.Now().Add(48 * time.Hour), "without a time": time.Unix(0, 0)} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, sftpYoungName, "the text")
			sftpClaimStart(t, server.source(t, nil), "night", "one")
			server.showTime(claim, shown)
			for _, start := range []sourceStart{sftpClaimRanAt(time.Minute, "next", "one", "night", "1a-x.md=the text"), sftpClaimRan("next", "one", "night", "1a-x.md=the text")} {
				_, err := server.source(t, nil).Begin(ctx, start)
				must(t, err)
				server.wantFiles(t, sftpMarkedFile+"=the text")
			}
			_, err := server.source(t, nil).Begin(ctx, old)
			must(t, err)
			server.wantFiles(t)
		})
	}
}

// A claimed file that ran and only waits for its rest stops nothing: no step of
// its chain and no new prompt of its name, and no report speaks of it.
func TestSFTPIdentityUploadRestsWithoutHoldingItsChain(t *testing.T) {
	ctx := context.Background()
	restFor(t, 10*time.Minute)
	for _, large := range []bool{false, true} {
		text := "1"
		if large { // Begin settles this one after the small ones.
			text = strings.Repeat("1", sftpSettleSmall+1)
		}
		server := startSFTPClaimServer(t)
		server.put(t, sftpYoungName, text)
		server.showTime("/prompts/"+sftpYoungName, time.Now().Add(-time.Minute))
		src := server.source(t, nil)
		lease, entries := sftpClaimStart(t, src, "night", "one")
		wantLeft(t, src.Finish(ctx, lease, true, entries))
		sftpClaimWantList(t, src, "")
		server.put(t, "2a-next.md", "2")
		lease, err := src.Begin(ctx, sftpClaimRanAt(0, "next", "one", "night", sftpYoungName+"="+text))
		must(t, err)
		sftpClaimWantList(t, src, "2a-next.md")
		server.put(t, sftpYoungName, "new")
		sftpClaimWantList(t, src, "1a-x.md 2a-next.md")
		entries = sftpClaimRead(t, src)
		lost, err := src.Claim(ctx, lease, entries)
		if err != nil || len(lost) != 0 {
			t.Fatalf("Claim lost %+v, %v", lost, err)
		}
		wantLeft(t, src.Finish(ctx, lease, true, entries))
		server.wantFiles(t, sftpMarkedFile+"="+text)
		sftpClaimWantList(t, server.source(t, nil), "") // Every NightAgent sees the mark.
	}
}

// The clock of Begin is asked for once and goes on. Its folder does not stay, so
// Claim makes it anew with the time of then.
func TestSFTPIdentityUploadClockGoesOn(t *testing.T) {
	server := startSFTPClaimServer(t)
	src := server.source(t, nil)
	folder := sftpClaimFolder("one", "next", "drop")
	made := 0
	server.hook(nil, func(method, from, _ string) error {
		if method == "Mkdir" && strings.HasSuffix(from, "/next.drop") {
			made++
			server.setTime(from, time.Now().Add(-time.Hour)) // The server's clock is late.
		}
		return nil
	})
	must(t, src.withWrite(context.Background(), func(conn *sftpConn) error {
		clock := src.beginClock(conn, folder)
		first, err := clock()
		must(t, err)
		time.Sleep(30 * time.Millisecond)
		second, err := clock()
		must(t, err)
		if passed := second.Sub(first); passed < 30*time.Millisecond || passed > 10*time.Second {
			t.Errorf("the clock went on by %s", passed)
		}
		if late := time.Since(second); late < 59*time.Minute || late > 61*time.Minute {
			t.Errorf("the clock is %s late, want that of the server", late)
		}
		return nil
	}))
	server.hook(nil, nil)
	if names := server.names(t, "/prompts/.nightagent/claims/one"); made != 1 || len(names) != 1 {
		t.Errorf("the folder was made %d times, and the server has %q", made, names)
	}
}

// The time of the file decides alone when it is usable.
func TestSFTPIdentityUploadRestedTable(t *testing.T) {
	restFor(t, 10*time.Minute)
	now := time.Unix(1_800_000_000, 0)
	for _, test := range []struct {
		what    string
		changed time.Time
		runAge  time.Duration
		want    bool
	}{
		{"old", now.Add(-10*time.Minute - time.Second), 0, true},
		{"old by the whole seconds of SFTP only", now.Add(-10 * time.Minute), time.Hour, false},
		{"young, and the run is old", now.Add(-10*time.Minute + time.Second), time.Hour, false},
		{"a little ahead, and the run is old", now.Add(time.Minute), time.Hour, false},
		{"in the future, and the run is old", now.Add(time.Minute + time.Second), 10 * time.Minute, true},
		{"in the future, and the run is new", now.Add(time.Hour), 10*time.Minute - time.Second, false},
		{"no time, and the run is old", time.Unix(0, 0), 10 * time.Minute, true},
		{"no time, and the run is new", time.Unix(0, 0), 0, false},
	} {
		if got := sftpRested(test.changed, now, test.runAge); got != test.want {
			t.Errorf("%s: rested is %t, want %t", test.what, got, test.want)
		}
	}
	if age := sftpRunAge(time.Time{}); age != 0 {
		t.Errorf("a run without a time is %s old, want 0", age)
	}
}
