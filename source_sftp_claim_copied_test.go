package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// sftpCopiedStarts is an engine with one SFTP source whose prompt was added to
// the chain from there. begin makes a start and gives the texts of its run, or
// none when nothing was there to start.
func sftpCopiedStarts(t *testing.T, server *sftpClaimServer, name string, timeout time.Duration) (begin func() []string) {
	t.Helper()
	src := server.source(t, func(config *sourceConfig) { config.ScheduleByName, config.Timeout = true, timeout })
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src.settings = s
	e := withSources(t, s, src)
	if answer := send(e, http.MethodPost, "/api/queue", `{"source":"drop","file":"`+name+`","new_chain":true}`, nil); answer.Code != http.StatusCreated {
		t.Fatalf("the prompt was not added to the chain: %d %s", answer.Code, answer.Body)
	}
	return func() []string {
		t.Helper()
		r, err := triggered(e, "manual")
		var failed *startError
		if errors.As(err, &failed) && failed.Reason == "nothing" {
			return nil
		}
		must(t, err)
		var texts []string
		for _, step := range r.Steps {
			raw, err := os.ReadFile(filepath.Join(s.folder("archive"), r.ID, step.Name))
			must(t, err)
			texts = append(texts, string(raw))
		}
		locked(e, r.ID, func(r *run) { r.Finished = time.Now() }) // so that the next one can start
		return texts
	}
}

// The copy of a prompt runs from the chain, so the start must remove the
// original, whatever becomes of the other prompts of its name chain. Otherwise
// the next start runs its text again.
func TestSFTPClaimCopiedPromptRunsOnce(t *testing.T) {
	quietFor(t, 300*time.Millisecond)
	// uploading keeps a prompt changing until the returned function is called.
	uploading := func(server *sftpClaimServer, name string) (stop func()) {
		server.fresh(name)
		over, stopped := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(stopped)
			for second := 3; ; second++ {
				select {
				case <-over:
					return
				case <-time.After(20 * time.Millisecond):
					server.showTime("/prompts/"+name, time.Now().Add(time.Duration(second)*time.Second))
				}
			}
		}()
		return func() { close(over); <-stopped }
	}
	for what, names := range map[string][2]string{
		"another prompt of its chain is being uploaded": {"1a-x.md", "2a-big.md"},
		"the names have no letter":                      {"1-x.md", "2-big.md"},
	} {
		t.Run(what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, names[0], "the text")
			begin := sftpCopiedStarts(t, server, names[0], 5*time.Second)
			server.put(t, names[1], "a part")
			stop := uploading(server, names[1])
			ran := begin()
			stop()
			if !slices.Equal(ran, []string{"the text"}) {
				t.Fatalf("the run has %q", ran)
			}
			server.wantFiles(t, "/prompts/"+names[1]+"=a part")
			server.put(t, names[1], "all of it")
			if ran = begin(); !slices.Equal(ran, []string{"all of it"}) {
				t.Fatalf("the next run has %q", ran)
			}
			server.wantFiles(t)
		})
	}
	t.Run("it is from just now, and the time limit is short", func(t *testing.T) {
		quietFor(t, 10*time.Second)
		restFor(t, 10*time.Minute)
		server := startSFTPClaimServer(t)
		server.put(t, "1a-x.md", "the text")
		begin := sftpCopiedStarts(t, server, "1a-x.md", 5*time.Second)
		server.fresh("1a-x.md")
		if ran := begin(); !slices.Equal(ran, []string{"the text"}) {
			t.Fatalf("the run has %q", ran)
		}
		if files := server.files(t, "/prompts"); len(files) != 1 || !strings.Contains(files[0], "/claims/") {
			t.Fatalf("the server has %q, want the original in its claim", files)
		}
		claim, _, _ := strings.Cut(server.files(t, "/prompts")[0], "=")
		server.showTime(claim, time.Now().Add(-time.Hour))
		if ran := begin(); len(ran) != 0 {
			t.Fatalf("the next run has %q", ran)
		}
		server.wantFiles(t)
	})
	t.Run("only its time changes", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-x.md", "the text")
		begin := sftpCopiedStarts(t, server, "1a-x.md", 5*time.Second)
		server.hook(func(method, from, _ string) error {
			if method == "PosixRename" {
				server.setTime(from, time.Now().Add(-30*time.Minute))
			}
			return nil
		}, nil)
		ran := begin()
		server.hook(nil, nil)
		if !slices.Equal(ran, []string{"the text"}) {
			t.Fatalf("the run has %q", ran)
		}
		server.wantFiles(t)
		if ran = begin(); len(ran) != 0 {
			t.Fatalf("the next run has %q", ran)
		}
	})
}

// An original from just now can still be open in an upload. It has not rested, so
// it is not deleted at the end of its start, which is no failure, and a later
// start compares it.
func TestSFTPClaimCopiedPromptFromJustNowWaitsClaimed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // never the quiet time
	defer cancel()
	claim := sftpClaimPath("one", "night", "drop", "1a-x.md")
	for _, test := range []struct{ what, late, want string }{
		{"the same text", "", ""},
		{"another text", "the text and the rest", "/prompts/1a-x.md=the text and the rest"},
	} {
		t.Run(test.what, func(t *testing.T) {
			quietFor(t, 30*time.Minute)
			restFor(t, 30*time.Minute)
			server := startSFTPClaimServer(t)
			server.put(t, "1a-x.md", "the text", "2a-old.md", "old")
			server.fresh("1a-x.md")
			src, lease, entries := sftpQuietBegin(t, server)
			entries[0].Copied = true
			lost, err := src.Claim(ctx, lease, entries)
			if err != nil || len(lost) != 0 {
				t.Fatalf("Claim lost %+v, %v", lost, err)
			}
			if left := src.Finish(ctx, lease, true, entries); len(left) != 0 {
				t.Fatalf("Finish left %+v", left)
			}
			server.wantFiles(t, claim+".ran=the text")
			if test.late != "" {
				server.upload(t, claim+".ran", test.late)
			} else {
				server.showTime(claim+".ran", time.Now().Add(-time.Hour))
			}
			_, err = server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", "1a-x.md=the text", "2a-old.md=old"))
			must(t, err)
			if test.want == "" {
				server.wantFiles(t)
			} else {
				server.wantFiles(t, test.want)
			}
		})
	}
}
