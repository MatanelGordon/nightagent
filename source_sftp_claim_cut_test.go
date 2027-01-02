package main

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// cutAt ends every connection at the numbered command that changes something:
// before the server does it, or when it is done and its answer is not sent yet.
// reached says whether there was such a command.
func (s *sftpClaimServer) cutAt(number int, done bool) (reached func() bool) {
	count := 0
	cut := func(string, string, string) error {
		if count++; count != number {
			return nil
		}
		s.Drop()
		if done {
			return nil
		}
		return sftp.ErrSSHFxFailure // nobody hears it, and the command is not done
	}
	if done {
		s.hook(nil, cut)
	} else {
		s.hook(cut, nil)
	}
	return func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return count >= number
	}
}

// A start is cut at each command that it sends, and then NightAgent starts
// again. Whatever the moment, a prompt that ran is gone, and one that did not
// run is in the folder with its text. None is lost and none can run twice.
func TestSFTPClaimCutAtEveryStep(t *testing.T) {
	ctx := context.Background()
	prompts := []string{"1a-one.md", "first", "1b-other.md", "other", "2a-two.md", "second"}
	waiting := []string{"/prompts/1a-one.md=first", "/prompts/1b-other.md=other", "/prompts/2a-two.md=second"}
	// Each start does its work with the cut and says whether its run was made.
	starts := map[string]func(t *testing.T, server *sftpClaimServer, cut func()) (ran bool){
		"claim and run": func(t *testing.T, server *sftpClaimServer, cut func()) bool {
			src := server.source(t, nil)
			entries := sftpClaimRead(t, src)
			cut()
			lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
			if err != nil {
				return false
			}
			lost, err := src.Claim(ctx, lease, entries)
			if err == nil && len(lost) != 0 {
				t.Fatalf("lost %+v", lost)
			}
			src.Finish(ctx, lease, err == nil, entries)
			return err == nil
		},
		"claim and release": func(t *testing.T, server *sftpClaimServer, cut func()) bool {
			src := server.source(t, nil)
			lease, entries := sftpClaimStart(t, src, "night", "one")
			cut()
			src.Finish(ctx, lease, false, entries)
			return false
		},
		"settle a run": func(t *testing.T, server *sftpClaimServer, cut func()) bool {
			sftpClaimStart(t, server.source(t, nil), "night", "one")
			cut()
			_, _ = server.source(t, nil).Begin(ctx, sftpClaimRan("second", "one", "night", "1a-one.md", "1b-other.md", "2a-two.md"))
			return true
		},
		"settle no run": func(t *testing.T, server *sftpClaimServer, cut func()) bool {
			sftpClaimStart(t, server.source(t, nil), "night", "one")
			cut()
			_, _ = server.source(t, nil).Begin(ctx, sourceStart{Token: "second", Instance: "one"})
			return false
		},
	}
	for name, start := range starts {
		for _, done := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, command done %t", name, done), func(t *testing.T) {
				for number := 1; ; number++ {
					server := startSFTPClaimServer(t)
					server.put(t, prompts...)
					var reached func() bool
					ran := start(t, server, func() { reached = server.cutAt(number, done) })
					server.hook(nil, nil)
					if !reached() {
						if number < 4 {
							t.Fatalf("only %d commands were cut", number-1)
						}
						return
					}
					next := sourceStart{Token: "next", Instance: "one"}
					want := waiting
					if ran {
						next, want = sftpClaimRan("next", "one", "night", "1a-one.md", "1b-other.md", "2a-two.md"), nil
					}
					_, err := server.source(t, nil).Begin(ctx, next)
					must(t, err)
					if got := server.files(t, "/prompts"); !slices.Equal(got, want) {
						t.Fatalf("cut at command %d, ran %t: the server has %q, want %q", number, ran, got, want)
					}
				}
			})
		}
	}
}

// A whole start of the engine, beside another NightAgent that has the first step
// of one chain: the run gets the free chain, its prompts leave the server, and
// the rest of the other chain waits.
func TestSFTPClaimByAStartOfTheEngine(t *testing.T) {
	server := startSFTPClaimServer(t)
	server.put(t, "1b-theirs.md", "Theirs")
	sftpClaimStart(t, server.source(t, nil), "night", "another")
	server.put(t, "1a-one.md", "First", "2a-two.md", "Second", "2b-waits.md", "Waits")
	src := server.source(t, func(config *sourceConfig) { config.ScheduleByName = true })
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src.settings = s
	e := withSources(t, s, src)
	e.mu.Lock()
	r, err := e.trigger("manual", time.Now())
	var steps []string
	if err == nil {
		for _, step := range r.Steps {
			steps = append(steps, step.Source+" "+step.File)
		}
	}
	e.mu.Unlock()
	must(t, err)
	if !slices.Equal(steps, []string{"drop 1a-one.md", "drop 2a-two.md"}) {
		t.Fatalf("the run has the steps %q", steps)
	}
	server.wantFiles(t, sftpClaimPath("another", "night", "drop", "1b-theirs.md")+"=Theirs", "/prompts/2b-waits.md=Waits")
}
