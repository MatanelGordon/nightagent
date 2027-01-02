package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// collectS3 claims the free prompts and copies their files, as a start does.
func collectS3(t *testing.T, ctx context.Context, src *s3Source, token string) (sourceLease, []sourceEntry) {
	t.Helper()
	entries := readAll(t, ctx, src)
	lease, err := src.Begin(ctx, sourceStart{Token: token, Instance: "instance"})
	must(t, err)
	lost, err := claimCollectedSource(ctx, src, lease, entries)
	if err != nil || len(lost) != 0 {
		t.Fatalf("claim = %+v, %v", lost, err)
	}
	to := t.TempDir()
	for i := range entries {
		entries[i].Files, err = src.CopyFiles(ctx, entries[i].Name, filepath.Join(to, entries[i].Name), filesLimits{MaxCount: 10, MaxBytes: 100})
		must(t, err)
	}
	must(t, refreshCollectedClaim(ctx, src, lease, entries))
	return lease, entries
}

// A run removes only the files it took. The claim holds which ones those are,
// so a start after a crash knows it as well.
func TestS3ClaimTakenFiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const (
		prompt = "team/inbox/1a-one.md"
		one    = "team/inbox/1a-one.files/one.txt"
		two    = "team/inbox/1a-one.files/sub/two.txt"
		added  = "team/inbox/1a-one.files/zoe.txt"
	)
	open := func(t *testing.T) (*fakeS3, *s3Source) {
		t.Helper()
		fake := newFakeS3(t)
		fake.put(prompt, "One")
		fake.put(one, "one")
		fake.put(two, "two")
		return fake, testS3Source(t, fake)
	}
	// Both ways to end a run that has the prompt: its own end, and the next
	// start after a crash, which has only the claim.
	ends := map[string]func(*testing.T, *fakeS3, *s3Source, sourceLease, []sourceEntry) string{
		"finish": func(t *testing.T, _ *fakeS3, src *s3Source, lease sourceLease, entries []sourceEntry) string {
			var why []string
			for _, left := range src.Finish(ctx, lease, true, entries) {
				why = append(why, left.Why)
			}
			return strings.Join(why, " ")
		},
		"after a crash": func(t *testing.T, fake *fakeS3, _ *s3Source, _ sourceLease, _ []sourceEntry) string {
			next := testS3Source(t, fake)
			_, err := next.Begin(ctx, sourceStart{Token: "two", Instance: "instance", Committed: map[string]bool{"one": true}})
			must(t, err)
			if len(next.held) != 0 {
				t.Errorf("held = %v", next.held)
			}
			return ""
		},
	}
	tests := []struct {
		name   string
		change func(*fakeS3)
		why    string
		stay   []string
	}{
		{"nothing changed", func(*fakeS3) {}, "", nil},
		{"one added", func(f *fakeS3) { f.put(added, "new") }, "changed", []string{one, two, added, prompt}},
		{"one changed", func(f *fakeS3) { f.put(two, "other") }, "changed", []string{one, two, prompt}},
		{"one put back", func(f *fakeS3) { f.put(two, "two") }, "changed", []string{one, two, prompt}},
		{"one gone", func(f *fakeS3) { f.drop(two) }, "changed", []string{one, prompt}},
		{"changed after the prompt went", func(f *fakeS3) {
			f.before = func(method, key string) {
				if method == "DELETE" && key == prompt {
					f.put(two, "other")
					f.put(added, "new")
				}
			}
		}, "changed", []string{two, added}},
		{"changed just before it goes", func(f *fakeS3) {
			f.before = func(method, key string) {
				if method == "DELETE" && key == two {
					f.put(two, "other")
				}
			}
		}, "changed", []string{two}},
	}
	for end, finish := range ends {
		for _, test := range tests {
			t.Run(end+", "+test.name, func(t *testing.T) {
				fake, src := open(t)
				lease, entries := collectS3(t, ctx, src, "one")
				test.change(fake)
				why := finish(t, fake, src, lease, entries)
				if end == "finish" && why != test.why {
					t.Errorf("why = %q, want %q", why, test.why)
				}
				if keys := fake.keys("team/"); !slices.Equal(keys, test.stay) {
					t.Errorf("objects = %q, want %q", keys, test.stay)
				}
			})
		}
	}

	t.Run("a claim that does not say which", func(t *testing.T) {
		fake, src := open(t)
		_, entries := collectS3(t, ctx, src, "one")
		fake.put(src.claimKey(entries[0]), `{"instance":"instance","token":"one","name":"1a-one.md","etag":"`+entries[0].Version+
			`","last_modified":"`+entries[0].Changed.Format(time.RFC3339)+`"}`)
		if why := ends["after a crash"](t, fake, src, sourceLease{}, nil); why != "" {
			t.Fatal(why)
		}
		if keys := fake.keys("team/"); !slices.Equal(keys, []string{one, two}) {
			t.Fatalf("objects = %q", keys)
		}
	})
	t.Run("files that came after the copy", func(t *testing.T) {
		fake := newFakeS3(t)
		src := testS3Source(t, fake)
		fake.put(prompt, "One")
		lease, entries := collectS3(t, ctx, src, "one")
		fake.put(one, "late")
		if why := ends["finish"](t, fake, src, lease, entries); why != "changed" || !slices.Equal(fake.keys("team/"), []string{one, prompt}) {
			t.Fatalf("why = %q, objects %q", why, fake.keys(""))
		}
	})
	t.Run("a refresh that fails is released", func(t *testing.T) {
		fake, src := open(t)
		entries := readAll(t, ctx, src)
		lease, err := src.Begin(ctx, sourceStart{Token: "one", Instance: "instance"})
		must(t, err)
		_, err = claimCollectedSource(ctx, src, lease, entries)
		must(t, err)
		entries[0].Files, err = src.CopyFiles(ctx, entries[0].Name, filepath.Join(t.TempDir(), "to"), filesLimits{})
		must(t, err)
		fake.dropPutReply[src.claimKey(entries[0])] = 100 // written, but no answer comes
		if err = refreshCollectedClaim(ctx, src, lease, entries); err == nil {
			t.Fatal("the refresh did not fail")
		}
		if left := src.Finish(ctx, lease, false, entries); len(left) != 0 || !slices.Equal(fake.keys("team/"), []string{one, two, prompt}) {
			t.Fatalf("left = %+v, objects %q", left, fake.keys(""))
		}
	})
	// The queue already has a copy of the prompt, so the start only clears it.
	for name, change := range map[string]string{"same": "", "other": "other"} {
		t.Run("a queued copy with the "+name+" files", func(t *testing.T) {
			fake, src := open(t)
			queued, err := src.CopyFiles(ctx, "1a-one.md", filepath.Join(t.TempDir(), "to"), filesLimits{})
			must(t, err)
			entries := readAll(t, ctx, src)
			entries[0].Files = &filesManifest{Count: queued.Count, Bytes: queued.Bytes, Digest: queued.Digest}
			want, why := []string(nil), ""
			if change != "" {
				fake.put(two, change)
				want, why = []string{one, two, prompt}, "changed"
			}
			lease, err := src.Begin(ctx, sourceStart{Token: "one", Instance: "instance"})
			must(t, err)
			_, err = claimCollectedSource(ctx, src, lease, entries)
			must(t, err)
			if got := ends["finish"](t, fake, src, lease, entries); got != why || !slices.Equal(fake.keys("team/"), want) {
				t.Fatalf("why = %q, objects %q", got, fake.keys(""))
			}
		})
	}
}

// What the queued copy has decides, not the limit of today. A lower limit than
// its files refuses them, and that must not read as other files.
func TestS3ClaimQueuedCopyUnderALowerLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const (
		prompt = "team/inbox/1a-one.md"
		one    = "team/inbox/1a-one.files/one.txt"
		two    = "team/inbox/1a-one.files/sub/two.txt"
		added  = "team/inbox/1a-one.files/zoe.txt"
	)
	// queued is a start that has the prompt as a copy in the chain, with files of
	// "have" and a limit that is lower than them.
	queued := func(t *testing.T, change func(*fakeS3), have func(*filesManifest)) (*fakeS3, *s3Source, sourceLease, []sourceEntry) {
		t.Helper()
		fake := newFakeS3(t)
		fake.put(prompt, "One")
		fake.put(one, "one")
		fake.put(two, "two")
		src := testS3Source(t, fake)
		manifest, err := src.readFiles(ctx, "1a-one.md", filesLimits{}, func(string, []byte) error { return nil })
		must(t, err)
		manifest.objects = nil
		have(manifest)
		change(fake)
		entries := readAll(t, ctx, src)
		entries[0].Files, entries[0].Copied, entries[0].Left = manifest, true, true
		lease, err := src.Begin(ctx, sourceStart{Token: "one", Instance: "instance"})
		must(t, err)
		src.limits = filesLimits{MaxCount: 1, MaxBytes: 4}
		fake.mu.Lock()
		fake.requests = nil
		fake.mu.Unlock()
		if lost, err := src.claimCollected(ctx, lease, entries); err != nil || len(lost) != 0 {
			t.Fatalf("claim = %+v, %v", lost, err)
		}
		return fake, src, lease, entries
	}
	same := func(*filesManifest) {}
	for _, crash := range []bool{false, true} {
		t.Run(fmt.Sprintf("the same files, crash %t", crash), func(t *testing.T) {
			fake, src, lease, entries := queued(t, func(*fakeS3) {}, same)
			if crash {
				next := testS3Source(t, fake)
				_, err := next.Begin(ctx, sourceStart{Token: "two", Instance: "instance", Committed: map[string]bool{"one": true}})
				must(t, err)
			} else if left := src.Finish(ctx, lease, true, entries); len(left) != 0 {
				t.Errorf("finish = %+v", left)
			}
			if keys := fake.keys("team/"); len(keys) != 0 {
				t.Errorf("objects = %q, want none", keys)
			}
		})
	}
	changed := map[string]struct {
		change func(*fakeS3)
		have   func(*filesManifest)
		stay   []string
	}{
		"one more file":        {func(f *fakeS3) { f.put(added, "new") }, same, []string{one, two, added, prompt}},
		"a larger file":        {func(f *fakeS3) { f.put(two, "twoo") }, same, []string{one, two, prompt}},
		"a copy without files": {func(f *fakeS3) { f.drop(two); f.put(one, "") },
			func(m *filesManifest) { *m = filesManifest{} }, []string{one, prompt}},
		"a large file in the place of an empty one": {func(f *fakeS3) { f.drop(two); f.put(one, "large") },
			func(m *filesManifest) { m.Count, m.Bytes = 1, 0 }, []string{one, prompt}},
	}
	for name, test := range changed {
		t.Run(name, func(t *testing.T) {
			fake, src, lease, entries := queued(t, test.change, test.have)
			left := src.Finish(ctx, lease, true, entries)
			if len(left) != 1 || left[0].Why != "changed" {
				t.Errorf("finish = %+v, want changed", left)
			}
			if keys := fake.keys("team/"); !slices.Equal(keys, test.stay) {
				t.Errorf("objects = %q, want %q", keys, test.stay)
			}
			for _, request := range fake.requests { // What is over the copy is refused by its size.
				if strings.HasPrefix(request, "GET ") && strings.Contains(request, "1a-one.files/") {
					t.Errorf("the start read a file that is not of the copy: %s", request)
				}
			}
		})
	}
}
