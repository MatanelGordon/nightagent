package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// The chain holds an older text of a prompt, and a start claims the newer one
// from the server. The connection ends in the claim, and the server refuses to
// give it back. The run is made with the older text alone, so the newer one has
// not run, although its name has.
func TestSFTPClaimNewerTextIsNotTakenForTheOlderOne(t *testing.T) {
	const name = "1a-x.md"
	server := startSFTPClaimServer(t)
	server.put(t, name, "older")
	src := server.source(t, func(config *sourceConfig) { config.ScheduleByName = true })
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src.settings = s
	e := withSources(t, s, src)
	if answer := send(e, http.MethodPost, "/api/queue", `{"source":"drop","file":"`+name+`","new_chain":true}`, nil); answer.Code != http.StatusCreated {
		t.Fatalf("the prompt was not added to the chain: %d %s", answer.Code, answer.Body)
	}
	server.put(t, name, "the newer text")
	server.hook(func(method, _, _ string) error {
		if method == "Rename" {
			return sftp.ErrSSHFxPermissionDenied
		}
		return nil
	}, func(method, _, _ string) error {
		if method == "PosixRename" {
			server.Drop()
		}
		return nil
	})
	wantRun := func(text string) {
		t.Helper()
		r, err := triggered(e, "manual")
		must(t, err)
		if len(r.Steps) != 1 || r.Steps[0].Source != "drop" || r.Steps[0].sourceFile() != name {
			t.Fatalf("the run has %d steps, the first is %+v", len(r.Steps), r.Steps[0])
		}
		if r.Steps[0].SourceDigest != digest([]byte(text)) || r.Steps[0].Digest != "" {
			t.Errorf("the step has the digests %q and %q", r.Steps[0].SourceDigest, r.Steps[0].Digest)
		}
		raw, err := os.ReadFile(filepath.Join(s.folder("archive"), r.ID, r.Steps[0].Name))
		must(t, err)
		if string(raw) != text {
			t.Fatalf("the run has the text %q, want %q", raw, text)
		}
		locked(e, r.ID, func(r *run) { r.Finished = time.Now() }) // so that the next one can start
	}
	wantRun("older")
	server.hook(nil, nil)
	if files := server.files(t, "/prompts"); len(files) != 1 || files[0] == "/prompts/"+name+"=the newer text" {
		t.Fatalf("the server has %q, want the newer text in a claim", files)
	}
	wantRun("the newer text")
	server.wantFiles(t)
}

// A prompt is replaced after the start read it, and the connection ends at each
// question of the claim. The new text never counts as claimed, and a run that has
// the old one does not delete it.
func TestSFTPClaimNewerTextSurvivesEveryCut(t *testing.T) {
	ctx := context.Background()
	for what, text := range map[string]string{"another size": "a longer text", "the same size and second": "new"} {
		for _, done := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, command done %t", what, done), func(t *testing.T) {
				for number := 1; ; number++ {
					server := startSFTPClaimServer(t)
					server.put(t, "1a-one.md", "old")
					src := server.source(t, nil)
					lease, err := src.Begin(ctx, sourceStart{Token: "night", Instance: "one"})
					must(t, err)
					entries := sftpClaimRead(t, src)
					server.put(t, "1a-one.md", text)
					server.showTime("/prompts/1a-one.md", entries[0].Changed)
					reached := server.cutAt(number, done)
					lost, err := src.Claim(ctx, lease, entries)
					server.hook(nil, nil)
					server.onLook(nil)
					if err == nil && len(lost) != 1 {
						t.Fatalf("cut at question %d: the new text counts as claimed", number)
					}
					// The run has the old text from the chain.
					_, err = server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", "1a-one.md=old"))
					must(t, err)
					server.wantFiles(t, "/prompts/1a-one.md="+text)
					if !reached() {
						if number < 10 {
							t.Fatalf("only %d questions were cut", number-1)
						}
						return
					}
				}
			})
		}
	}
}

// What the next start does with a claimed file goes by the texts that the run has
// of its name. They can be two, and a run from an earlier release knows none.
func TestSFTPClaimNewerTextIsComparedWithTheRun(t *testing.T) {
	ctx := context.Background()
	const folder, aside = "/prompts/1a-one.md=", "/prompts/.nightagent/replaced/night/1a-one.md="
	for _, test := range []struct {
		what, claimed string
		ran           []string
		want          []string
	}{
		{"the text of the chain", "old", []string{"1a-one.md=old", "1a-one.md=new"}, nil},
		{"the text of the source", "new", []string{"1a-one.md=old", "1a-one.md=new"}, nil},
		{"neither of two", "newest", []string{"1a-one.md=old", "1a-one.md=new"}, []string{folder + "newest"}},
		{"no text is known", "old", []string{"1a-one.md"}, []string{aside + "old"}},
		{"it is the one that is known", "old", []string{"1a-one.md", "1a-one.md=old"}, nil},
		{"it may be the one that is not known", "new", []string{"1a-one.md", "1a-one.md=old"}, []string{aside + "new"}},
		{"another name ran", "old", []string{"1b-two.md=old"}, []string{folder + "old"}},
	} {
		t.Run(test.what, func(t *testing.T) {
			server := startSFTPClaimServer(t)
			server.put(t, "1a-one.md", test.claimed)
			sftpClaimStart(t, server.source(t, nil), "night", "one")
			_, err := server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", test.ran...))
			must(t, err)
			server.wantFiles(t, test.want...)
		})
	}
	t.Run("a new prompt has the name", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "newer")
		sftpClaimStart(t, server.source(t, nil), "night", "one")
		server.put(t, "1a-one.md", "newest")
		_, err := server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", "1a-one.md=old"))
		must(t, err)
		server.wantFiles(t, folder+"newest", aside+"newer")
	})
	t.Run("it cannot be read", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "old")
		sftpClaimStart(t, server.source(t, nil), "night", "one")
		server.onLook(func(method, _ string) error {
			if method == "Open" {
				return sftp.ErrSSHFxPermissionDenied
			}
			return nil
		})
		_, err := server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", "1a-one.md=old"))
		must(t, err)
		server.onLook(nil)
		server.wantFiles(t, aside+"old")
	})
}

// A claimed file is written to after its text was compared and before it is
// deleted. Then it stays claimed, and the next start compares it again.
func TestSFTPClaimThatChangesBeforeTheDeleteStays(t *testing.T) {
	ctx := context.Background()
	claim := sftpClaimPath("one", "night", "drop", "1a-one.md")
	ran := sftpClaimRan("next", "one", "night", "1a-one.md=old")
	// changeAt gives the file another time at the numbered look at it.
	changeAt := func(server *sftpClaimServer, number int) {
		looks := 0
		server.onLook(func(method, name string) error {
			if method == "Lstat" && name == claim {
				if looks++; looks == number {
					server.setTime(claim, time.Now().Add(time.Minute))
				}
			}
			return nil
		})
	}
	check := func(t *testing.T, server *sftpClaimServer, left []sourceLeft) {
		t.Helper()
		server.onLook(nil)
		if len(left) != 1 || left[0].Name != "1a-one.md" || left[0].Why != "claim_kept" || !errors.Is(left[0].Err, errSFTPClaimChanged) {
			t.Fatalf("Finish left %+v", left)
		}
		server.wantFiles(t, claim+"=old")
		server.upload(t, claim, "the whole text")
		_, err := server.source(t, nil).Begin(ctx, ran)
		must(t, err)
		server.wantFiles(t, "/prompts/1a-one.md=the whole text")
	}
	t.Run("Begin", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "old")
		sftpClaimStart(t, server.source(t, nil), "night", "one")
		changeAt(server, 3) // after the two looks of the read
		src := server.source(t, nil)
		lease, err := src.Begin(ctx, ran)
		must(t, err)
		check(t, server, src.Finish(ctx, lease, true, nil))
	})
	t.Run("Finish", func(t *testing.T) {
		server := startSFTPClaimServer(t)
		server.put(t, "1a-one.md", "old")
		src := server.source(t, nil)
		lease, entries := sftpClaimStart(t, src, "night", "one")
		changeAt(server, 3) // after the two looks of the read
		check(t, server, src.Finish(ctx, lease, true, entries))
	})
}

// The time of a start is enough for a part of what an earlier one left. Each
// start ends some of it, so a slow link does not stop the source for ever.
func TestSFTPClaimBeginMakesProgress(t *testing.T) {
	const count, questions = 12, 50
	server := startSFTPClaimServer(t)
	var prompts, ran []string
	for i := range count {
		name := fmt.Sprintf("1%c-work.md", 'a'+i)
		prompts, ran = append(prompts, name, name), append(ran, name+"="+name)
	}
	server.put(t, prompts...)
	sftpClaimStart(t, server.source(t, nil), "night", "one")
	before := count
	for round := 1; ; round++ {
		ctx, cancel := context.WithCancel(context.Background())
		asked := 0
		ask := func() error {
			if asked++; asked <= questions {
				return nil
			}
			cancel()
			return sftp.ErrSSHFxFailure
		}
		server.hook(func(string, string, string) error { return ask() }, nil)
		server.onLook(func(string, string) error { return ask() })
		_, err := server.source(t, nil).Begin(ctx, sftpClaimRan("next", "one", "night", ran...))
		cancel()
		server.hook(nil, nil)
		server.onLook(nil)
		left := len(server.files(t, "/prompts"))
		if left == 0 {
			if round < 2 {
				t.Fatal("one Begin had time for everything, so this tests nothing")
			}
			return
		}
		if err == nil {
			t.Fatalf("Begin %d worked with %d files left", round, left)
		}
		if left >= before {
			t.Fatalf("Begin %d ended nothing: %d files are left", round, left)
		}
		before = left
	}
}

// The texts of a run come from its steps, by the name in the source.
func TestSFTPClaimNewerTextCommittedTexts(t *testing.T) {
	got := committedTexts([]*run{
		{Token: "night", Steps: []*step{
			{Name: "1a-x.md", Source: "drop", SourceDigest: "a"},
			{Name: "1a-x-2.md", File: "1a-x.md", Source: "drop", SourceDigest: "b"},
			{Name: "1b-y.md", Source: "drop"},
			{Name: "1a-x.md"},
		}},
		{Steps: []*step{{Name: "1a-x.md", Source: "drop", SourceDigest: "c"}}},
	})
	if want := "map[:map[night:map[1a-x.md:[]]] drop:map[night:map[1a-x.md:[a b] 1b-y.md:[]]]]"; fmt.Sprint(got) != want {
		t.Fatalf("committedTexts = %v, want %s", got, want)
	}
	start := sourceStart{Committed: map[string]bool{"night": true}, Texts: got["drop"]}
	for _, test := range []struct {
		name, digest string
		want         claimEnd
	}{{"1a-x.md", "a", claimDelete}, {"1a-x.md", "b", claimDelete}, {"1a-x.md", "c", claimBack}, {"1b-y.md", "a", claimAside}, {"1b-y.md", "", claimAside}, {"1c-z.md", "a", claimAside}} {
		if end := claimEndOf(start.textsOf("night", test.name), claimText{digest: test.digest, rested: true}); end != test.want {
			t.Errorf("claimEndOf(%s, %q) = %d, want %d", test.name, test.digest, end, test.want)
		}
	}
}
