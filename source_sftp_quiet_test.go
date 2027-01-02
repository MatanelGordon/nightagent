package main

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"testing"
	"time"
)

// sftpQuietBegin begins a start and reads the free prompts.
func sftpQuietBegin(t *testing.T, server *sftpClaimServer) (*sftpSource, sourceLease, []sourceEntry) {
	t.Helper()
	src := server.source(t, nil)
	lease, err := src.Begin(context.Background(), sourceStart{Token: "night", Instance: "one"})
	must(t, err)
	return src, lease, sftpClaimRead(t, src)
}

// An upload writes while the start claims. The prompt stays where it is, and no
// step of its chain is taken. The other chain runs.
func TestSFTPQuietLeavesAPromptThatIsBeingWritten(t *testing.T) {
	quietFor(t, 300*time.Millisecond)
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1", "2a-two.md", "part", "3a-three.md", "3", "1b-other.md", "b")
	server.fresh("2a-two.md")
	src, lease, entries := sftpQuietBegin(t, server)
	var moved []string
	server.hook(func(method, from, _ string) error {
		if strings.HasSuffix(method, "Rename") {
			moved = append(moved, path.Base(from))
		}
		return nil
	}, nil)
	over, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for second := 3; ; second++ {
			server.showTime("/prompts/2a-two.md", time.Now().Add(time.Duration(second)*time.Second))
			select {
			case <-over:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	}()
	lost, err := src.Claim(context.Background(), lease, entries)
	close(over)
	<-stopped
	server.hook(nil, nil)
	must(t, err)
	if names := sftpClaimNames(lost); names != "1a-one.md 2a-two.md 3a-three.md" {
		t.Errorf("lost %q, want the chain with the upload", names)
	}
	if !slices.Equal(moved, []string{"1b-other.md"}) {
		t.Errorf("the start moved %q", moved)
	}
	server.wantFiles(t, "/prompts/1a-one.md=1", "/prompts/2a-two.md=part", "/prompts/3a-three.md=3", sftpClaimPath("one", "night", "drop", "1b-other.md")+"=b")
}

// A complete prompt from just now is taken after the wait, and nobody is kept
// from a write connection meanwhile. A time in the future is no reason to leave it.
func TestSFTPQuietTakesAFreshPromptAfterTheWait(t *testing.T) {
	quietFor(t, 300*time.Millisecond)
	for what, ahead := range map[string]time.Duration{"just now": 2 * time.Second, "in the future": 48 * time.Hour, "no time": 0} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", "1", "1b-two.md", "2")
			shown := time.Unix(0, 0) // as from a server that gives no times
			if ahead > 0 {
				shown = time.Now().Add(ahead)
			}
			server.showTime("/prompts/1a-one.md", shown)
			server.showTime("/prompts/1b-two.md", shown)
			src, lease, entries := sftpQuietBegin(t, server)
			type result struct {
				lost []sourceEntry
				err  error
			}
			claimed := make(chan result, 1)
			began := time.Now()
			go func() {
				lost, err := src.Claim(context.Background(), lease, entries)
				claimed <- result{lost, err}
			}()
			free := 0
			for {
				select {
				case got := <-claimed:
					if got.err != nil || len(got.lost) != 0 {
						t.Fatalf("Claim lost %+v, %v", got.lost, got.err)
					}
					if took := time.Since(began); took < sftpQuiet || took > 2*sftpQuiet+5*time.Second {
						t.Errorf("the claim took %s", took)
					}
					if free < 20 {
						t.Errorf("the write connection was seen free %d times during the wait", free)
					}
					server.wantFiles(t, sftpClaimPath("one", "night", "drop", "1a-one.md")+"=1", sftpClaimPath("one", "night", "drop", "1b-two.md")+"=2")
					return
				case <-time.After(2 * time.Millisecond):
					if src.PoolState().Write.InUse == 0 {
						free++
					}
				}
			}
		})
	}
}

func TestSFTPQuietDoesNotWaitForAnOldPrompt(t *testing.T) {
	quietFor(t, 30*time.Minute)
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	src, lease, entries := sftpQuietBegin(t, server)
	lost, err := src.Claim(context.Background(), lease, entries)
	if err != nil || len(lost) != 0 {
		t.Fatalf("Claim lost %+v, %v", lost, err)
	}
	server.wantFiles(t, sftpClaimPath("one", "night", "drop", "1a-one.md")+"=1")
}

// The start has not enough time left to watch the fresh prompt. It takes the
// others and leaves this one for the next start, which is no failure.
func TestSFTPQuietWithoutTheTimeToWait(t *testing.T) {
	quietFor(t, 10*time.Second)
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1", "2a-two.md", "2", "1b-old.md", "b")
	server.fresh("1a-one.md")
	src, lease, entries := sftpQuietBegin(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	began := time.Now()
	lost, err := src.Claim(ctx, lease, entries)
	if names := sftpClaimNames(lost); err != nil || names != "1a-one.md 2a-two.md" {
		t.Fatalf("Claim lost %q, %v", names, err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the claim took %s", took)
	}
	server.wantFiles(t, "/prompts/1a-one.md=1", "/prompts/2a-two.md=2", sftpClaimPath("one", "night", "drop", "1b-old.md")+"=b")
}

func TestSFTPQuietWaitEndsWithTheStart(t *testing.T) {
	quietFor(t, 20*time.Second)
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1")
	server.fresh("1a-one.md")
	src, lease, entries := sftpQuietBegin(t, server)
	ctx, cancel := context.WithCancel(context.Background())
	stop := time.AfterFunc(300*time.Millisecond, cancel)
	defer stop.Stop()
	began := time.Now()
	if _, err := src.Claim(ctx, lease, entries); !errors.Is(err, context.Canceled) {
		t.Fatalf("Claim = %v, want the end of the start", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the claim took %s", took)
	}
	server.wantFiles(t, "/prompts/1a-one.md=1")
}

// The answer to the claim of a fresh prompt is lost, and the same start claims
// again. The prompt is not in the folder any more, because this start has it.
func TestSFTPQuietClaimsAgainInOneStart(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1a-one.md", "1", "2a-two.md", "2")
	server.fresh("1a-one.md")
	src, lease, entries := sftpQuietBegin(t, server)
	server.hook(nil, func(method, _, _ string) error {
		if method == "PosixRename" {
			server.Drop()
		}
		return nil
	})
	if lost, err := src.Claim(context.Background(), lease, entries); err == nil {
		t.Fatalf("Claim worked and lost %+v", lost)
	}
	server.hook(nil, nil)
	lost, err := src.Claim(context.Background(), lease, entries)
	if err != nil || len(lost) != 0 {
		t.Fatalf("the second Claim lost %+v, %v", lost, err)
	}
	server.wantFiles(t, sftpClaimPath("one", "night", "drop", "1a-one.md")+"=1", sftpClaimPath("one", "night", "drop", "2a-two.md")+"=2")
}

// An upload stalled for longer than the wait, so a start took a part of it and
// then crashed. The rest came later, and no time on the server shows that. The
// next start gives the whole text back.
func TestSFTPQuietLateTextSurvivesACrash(t *testing.T) {
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", "1a-one.md")
	now := time.Now()
	for what, times := range map[string]struct{ file, folder time.Time }{
		"a later prompt was claimed after the last write":     {now.Add(-20 * time.Second), now.Add(-10 * time.Second)},
		"another claim was given back after the last write":   {now.Add(-20 * time.Second), now},
		"the uploader set an older time":                      {now.Add(-48 * time.Hour), now.Add(-20 * time.Second)},
		"the last write is newer, which a start always found": {now, now.Add(-20 * time.Second)},
	} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", "the first", "1b-two.md", "2")
			sftpClaimStart(t, server.source(t, nil), "night", "one")
			server.upload(t, claim, "the first part and the rest")
			server.showTime(claim, times.file)
			server.showTime(path.Dir(claim), times.folder)
			_, err := server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", "1a-one.md=the first", "1b-two.md=2"))
			must(t, err)
			server.wantFiles(t, "/prompts/1a-one.md=the first part and the rest")
		})
	}
}
