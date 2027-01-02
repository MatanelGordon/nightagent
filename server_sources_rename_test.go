package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const renameTo = `{"original":"1a-old.md","content":"New text"}`

// renameBucket is an engine on a by-name bucket with one prompt and two files.
// The instance is known, so that a test can act as it after a crash.
func renameBucket(t *testing.T) (*fakeS3, *engine, string) {
	t.Helper()
	fake := newFakeS3(t)
	s := quietSettings(t, nil)
	e := withSources(t, s, nightS3(t, s, fake, "bucket"))
	instance, err := sourceInstance(s)
	must(t, err)
	fake.put("team/inbox/1a-old.md", "Old text")
	fake.put("team/inbox/1a-old.files/a.txt", "a")
	fake.put("team/inbox/1a-old.files/sub/b.txt", "b")
	return fake, e, instance
}

// nightOf is one whole start of an instance. It gives each prompt that ran, as
// "name: text with files".
func nightOf(t *testing.T, fake *fakeS3, instance, token string) []string {
	t.Helper()
	ctx := context.Background()
	src := testS3Source(t, fake)
	lease, err := src.Begin(ctx, sourceStart{Token: token, Instance: instance})
	must(t, err)
	entries := readAll(t, ctx, src)
	lost, err := claimCollectedSource(ctx, src, lease, entries)
	must(t, err)
	entries = slices.DeleteFunc(entries, func(entry sourceEntry) bool {
		return slices.ContainsFunc(lost, func(item sourceEntry) bool { return item.Name == entry.Name })
	})
	var ran []string
	for i, entry := range entries {
		raw, _, err := src.Read(ctx, entry)
		must(t, err)
		to := filepath.Join(t.TempDir(), "files")
		entries[i].Files, err = src.CopyFiles(ctx, entry.Name, to, filesLimits{})
		must(t, err)
		text := entry.Name + ": " + string(raw) + " with"
		if entries[i].Files != nil {
			items, _, err := filesList(to, filesLimits{})
			must(t, err)
			for _, item := range items {
				text += " " + item.Path
			}
		}
		ran = append(ran, text)
	}
	must(t, refreshCollectedClaim(ctx, src, lease, entries))
	src.Finish(ctx, lease, true, entries)
	return ran
}

func wantOneRun(t *testing.T, ran []string) {
	t.Helper()
	if len(ran) != 1 || ran[0] != "1a-old.md: Old text with a.txt sub/b.txt" && ran[0] != "1b-new.md: New text with a.txt sub/b.txt" {
		t.Errorf("ran %q, want one of the two names with both files", ran)
	}
}

// Whatever the moment at which a start of any instance comes, one of the two
// names runs, with all files, and never both.
func TestS3RenameDuringAStart(t *testing.T) {
	for _, own := range []bool{false, true} {
		for at := 1; ; at++ {
			fake, e, instance := renameBucket(t)
			other := "another"
			if own {
				other = instance
			}
			requests, inside := 0, false
			var ran []string
			fake.before = func(string, string) {
				if inside {
					return
				}
				if requests++; requests == at {
					inside = true
					ran = nightOf(t, fake, other, "during")
					inside = false
				}
			}
			response := send(e, http.MethodPut, "/api/sources/bucket/prompts/1b-new.md", renameTo, nil)
			fake.before = nil
			if requests < at { // The rename has no more requests.
				if response.Code != http.StatusOK || at < 5 {
					t.Fatalf("rename answered %d after %d requests: %s", response.Code, requests, response.Body.String())
				}
				break
			}
			t.Run(fmt.Sprintf("own %t, request %d", own, at), func(t *testing.T) {
				ran = append(ran, nightOf(t, fake, other, "after")...)
				ran = append(ran, nightOf(t, fake, "third", "third")...)
				wantOneRun(t, ran)
				if keys := fake.keys("team/"); len(keys) != 0 {
					t.Errorf("objects = %q", keys)
				}
				if response.Code != http.StatusOK && response.Code != http.StatusConflict && response.Code != http.StatusNotFound {
					t.Errorf("rename answered %d: %s", response.Code, response.Body.String())
				}
			})
		}
	}
}

// NightAgent goes away at any request of a rename. Its next start, and before
// it one of another instance, still run the prompt once at most.
func TestS3RenameCrash(t *testing.T) {
	for _, served := range []bool{false, true} {
		for _, first := range []bool{false, true} {
			held := 0
			for at := 1; ; at++ {
				fake, e, instance := renameBucket(t)
				var mu sync.Mutex // A request can come while the one that broke still ends.
				requests, restarted := 0, false
				fake.cut = func(string, string) (bool, bool) {
					mu.Lock()
					defer mu.Unlock()
					if restarted {
						return false, false
					}
					requests++
					return requests > at || requests == at && !served, requests == at && served
				}
				_ = send(e, http.MethodPut, "/api/sources/bucket/prompts/1b-new.md", renameTo, nil)
				mu.Lock()
				restarted = true
				mu.Unlock()
				if requests < at {
					break
				}
				t.Run(fmt.Sprintf("served %t, another first %t, request %d", served, first, at), func(t *testing.T) {
					var ran []string
					if first {
						ran = nightOf(t, fake, "another", "another")
					}
					ran = append(ran, nightOf(t, fake, instance, "own")...)
					ran = append(ran, nightOf(t, fake, instance, "own2")...)
					ran = append(ran, nightOf(t, fake, "another", "another2")...)
					if len(ran) == 0 {
						// Only when it cannot be known whether the new name was there.
						if held++; len(fake.object("team/inbox/1a-old.md")) == 0 {
							t.Error("the prompt is lost")
						}
						return
					}
					wantOneRun(t, ran)
				})
			}
			if held > 2 {
				t.Errorf("%d requests leave a prompt that nobody runs", held)
			}
		}
	}
}

func TestS3RenameKeepsAReplacement(t *testing.T) {
	const old = "team/inbox/1a-old.md"
	fake, e, _ := renameBucket(t)
	fake.before = func(method, key string) {
		if method == http.MethodDelete && key == old && string(fake.object(old)) == "Old text" {
			fake.put(old, "Another prompt")
		}
	}
	response := send(e, http.MethodPut, "/api/sources/bucket/prompts/1b-new.md", renameTo, nil)
	if response.Code != http.StatusOK || string(fake.object(old)) != "Another prompt" || string(fake.object("team/inbox/1b-new.md")) != "New text" {
		t.Fatalf("rename answered %d, objects %q", response.Code, fake.all("team/inbox/"))
	}
}

func TestSourcesAPIRenameRefused(t *testing.T) {
	wantCode := func(t *testing.T, e *engine, source, code string) {
		t.Helper()
		response := send(e, http.MethodPut, "/api/sources/"+source+"/prompts/1b-new.md", renameTo, nil)
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"`+code+`"`) {
			t.Fatalf("rename answered %d: %s", response.Code, response.Body.String())
		}
	}
	t.Run("s3, claimed by another", func(t *testing.T) {
		fake, e, _ := renameBucket(t)
		collectS3(t, context.Background(), testS3Source(t, fake), "one")
		before := fake.all("team/inbox/")
		wantCode(t, e, "bucket", "prompt_held")
		if after := fake.all("team/inbox/"); !slices.Equal(after, before) {
			t.Fatalf("objects = %q", after)
		}
	})
	t.Run("s3, target taken meanwhile", func(t *testing.T) {
		fake, e, _ := renameBucket(t)
		fake.before = func(method, key string) {
			if method == http.MethodPut && key == "team/inbox/1b-new.md" {
				fake.put(key, "Theirs")
			}
		}
		wantCode(t, e, "bucket", "name_taken")
		if got := fake.all("team/"); !slices.Equal(got, []string{"inbox/1a-old.files/a.txt=a", "inbox/1a-old.files/sub/b.txt=b", "inbox/1a-old.md=Old text", "inbox/1b-new.md=Theirs"}) {
			t.Fatalf("objects = %q", got)
		}
	})
	t.Run("folder, a start has it", func(t *testing.T) {
		e, src := renameFolder(t)
		lease, err := src.Begin(t.Context(), sourceStart{Token: "one", Instance: "another"})
		must(t, err)
		wantCode(t, e, "bucket", "prompt_held")
		src.abandon(lease)
	})
	for _, whose := range []string{"another", "own"} {
		t.Run("folder, claimed by "+whose, func(t *testing.T) {
			e, src := renameFolder(t)
			instance, err := sourceInstance(e.s)
			must(t, err)
			if whose == "another" {
				instance = "another"
			}
			lease, err := src.Begin(t.Context(), sourceStart{Token: "one", Instance: instance})
			must(t, err)
			listed, err := src.List(t.Context())
			must(t, err)
			_, entry, err := src.Read(t.Context(), listed[0])
			must(t, err)
			_, err = src.claimCollected(t.Context(), lease, []sourceEntry{entry})
			must(t, err)
			src.abandon(lease)
			wantCode(t, e, "bucket", "prompt_held")
			if !exists(filepath.Join(src.inbox, "1a-old.md")) || exists(filepath.Join(src.inbox, "1b-new.md")) {
				t.Fatal("the refused rename changed the inbox")
			}
		})
	}
}

func renameFolder(t *testing.T) (*engine, *folderSource) {
	t.Helper()
	root := t.TempDir()
	must(t, os.Mkdir(filepath.Join(root, "inbox"), 0750))
	write(t, filepath.Join(root, "inbox", "1a-old.md"), "Old text")
	must(t, os.MkdirAll(filepath.Join(root, "inbox", "1a-old.files", "sub"), 0750))
	write(t, filepath.Join(root, "inbox", "1a-old.files", "a.txt"), "a")
	write(t, filepath.Join(root, "inbox", "1a-old.files", "sub", "b.txt"), "b")
	s := quietSettings(t, nil)
	config := sourceConfig{ID: "bucket", Kind: "folder", Name: "Team", Enabled: true, ScheduleByName: true, Snapshot: "move",
		Timeout: 30 * time.Second, Fields: map[string]any{"path": root, "inbox": "inbox", "outputs": ""}}
	opened, err := openFolderSource(config, sourceEnv{Settings: s, StateDir: t.TempDir()})
	must(t, err)
	src := opened.(*folderSource)
	return withSources(t, s, src), src
}

// listedPrompt is the only prompt of the inbox, as a listing gives it.
func listedPrompt(t *testing.T, src source) sourceEntry {
	t.Helper()
	listed, err := src.List(t.Context())
	if err != nil || len(listed) != 1 {
		t.Fatalf("listed = %+v, %v", listed, err)
	}
	return listed[0]
}

// stepContext calls look at each point where the work asks whether to go on.
type stepContext struct {
	context.Context
	look func()
}

func (c stepContext) Err() error { c.look(); return c.Context.Err() }

// In a folder the new name takes the place of the old one in one step, with its
// files there already, also for a program that does not know the lock.
func TestSourceFolderRenameIsOneStep(t *testing.T) {
	_, src := renameFolder(t)
	looks := 0
	look := func() {
		looks++
		oldName, newName := exists(filepath.Join(src.inbox, "1a-old.md")), exists(filepath.Join(src.inbox, "1b-new.md"))
		if oldName == newName {
			t.Errorf("look %d: old name %t, new name %t", looks, oldName, newName)
		}
		files := filepath.Join(src.inbox, "1a-old.files")
		if newName {
			files = filepath.Join(src.inbox, "1b-new.files")
		}
		if !exists(filepath.Join(files, "a.txt")) || !exists(filepath.Join(files, "sub", "b.txt")) {
			t.Errorf("look %d: the files are not complete, new name %t", looks, newName)
		}
	}
	must(t, src.renamePrompt(stepContext{t.Context(), look}, "", listedPrompt(t, src), "1b-new.md", []byte("New text"), true))
	if looks == 0 {
		t.Fatal("nobody looked")
	}
	look()
	entries, err := os.ReadDir(src.inbox)
	must(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{"1b-new.files", "1b-new.md"}) || string(mustRead(t, filepath.Join(src.inbox, "1b-new.md"))) != "New text" {
		t.Fatalf("inbox = %q", names)
	}
}

// Only the version that was listed goes away.
func TestSourceFolderRenameKeepsAReplacement(t *testing.T) {
	_, src := renameFolder(t)
	old, done := filepath.Join(src.inbox, "1a-old.md"), false
	listed := listedPrompt(t, src)
	err := src.renamePrompt(stepContext{t.Context(), func() {
		if !done && exists(filepath.Join(src.inbox, "1b-new.files")) {
			done = true
			write(t, old, "Another prompt")
		}
	}}, "", listed, "1b-new.md", []byte("New text"), true)
	if !done || !errors.Is(err, errRenameChanged) || string(mustRead(t, old)) != "Another prompt" || exists(filepath.Join(src.inbox, "1b-new.md")) {
		t.Fatalf("done %t, rename = %v", done, err)
	}
	if !exists(filepath.Join(src.inbox, "1a-old.files", "a.txt")) || exists(filepath.Join(src.inbox, "1b-new.files")) {
		t.Fatal("the files did not stay with the original")
	}
}
