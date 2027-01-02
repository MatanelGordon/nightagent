package main

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

// A claim of another NightAgent holds the object it was made for, with the files
// that were taken with it, and nothing that came in its place.
func TestS3ForeignClaims(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const prompt, file = "team/inbox/1a-one.md", "team/inbox/1a-one.files/one.txt"
	tests := []struct {
		name    string
		bare    bool // the other one crashed before it noted the files
		without bool // the prompt has no files when it is taken
		change  func(*fakeS3)
		free    bool
	}{
		{"nothing changed", false, false, func(*fakeS3) {}, false},
		{"nothing changed, no files", false, true, func(*fakeS3) {}, false},
		{"the prompt was put again with the same bytes", false, false, func(f *fakeS3) { f.put(prompt, "One") }, true},
		{"the prompt changed", false, false, func(f *fakeS3) { f.put(prompt, "Two") }, true},
		{"a file changed", false, false, func(f *fakeS3) { f.put(file, "two") }, true},
		{"a file was put again", false, false, func(f *fakeS3) { f.put(file, "one") }, true},
		{"a file went", false, false, func(f *fakeS3) { f.drop(file) }, true},
		{"a first file came", false, true, func(f *fakeS3) { f.put(file, "one") }, true},
		{"a file changed while the other one still copies", true, false, func(f *fakeS3) { f.put(file, "two") }, false},
		{"the prompt was put again while the other one still copies", true, false, func(f *fakeS3) { f.put(prompt, "One") }, true},
		{"what is there cannot be looked at", false, false, func(f *fakeS3) {
			f.put(file, "two")
			f.fail("HEAD "+prompt, 1000, http.StatusForbidden, "AccessDenied")
		}, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := newFakeS3(t)
			fake.put(prompt, "One")
			if !test.without {
				fake.put(file, "one")
			}
			first, second := testS3Source(t, fake), testS3Source(t, fake)
			if test.bare {
				lease, err := first.Begin(ctx, sourceStart{Token: "one", Instance: "instance"})
				must(t, err)
				lost, err := claimCollectedSource(ctx, first, lease, readAll(t, ctx, first))
				if err != nil || len(lost) != 0 {
					t.Fatalf("claim = %+v, %v", lost, err)
				}
			} else {
				collectS3(t, ctx, first, "one")
			}
			test.change(fake)

			lease, err := second.Begin(ctx, sourceStart{Token: "two", Instance: "another"})
			must(t, err)
			listed, err := second.List(ctx)
			must(t, err)
			if len(listed) != 1 || listed[0].Held == test.free {
				t.Fatalf("listed = %+v, want free %t", listed, test.free)
			}
			if !test.free {
				return
			}
			entries := readAll(t, ctx, second)
			lost, err := claimCollectedSource(ctx, second, lease, entries)
			if err != nil || len(lost) != 0 {
				t.Fatalf("claim of the new version: lost %+v, %v", lost, err)
			}
			entries[0].Files, err = second.CopyFiles(ctx, entries[0].Name, filepath.Join(t.TempDir(), "to"), filesLimits{})
			must(t, err)
			must(t, refreshCollectedClaim(ctx, second, lease, entries))
			// The first one comes back. The claim is not its own any more.
			if _, err = first.Begin(ctx, sourceStart{Token: "three", Instance: "instance", Committed: map[string]bool{"one": true}}); err != nil {
				t.Fatal(err)
			}
			if again, err := first.List(ctx); err != nil || len(again) != 1 || !again[0].Held {
				t.Fatalf("the first one lists %+v, %v", again, err)
			}
			if left := second.Finish(ctx, lease, true, entries); len(left) != 0 || len(fake.keys("team/")) != 0 {
				t.Fatalf("left = %+v, objects %q", left, fake.keys(""))
			}
		})
	}
}

// The owner of a claim that another one took over leaves the new claim alone.
func TestS3ClaimTakenOverWhileItRuns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const prompt, file = "team/inbox/1a-one.md", "team/inbox/1a-one.files/one.txt"
	for _, committed := range []bool{true, false} {
		fake := newFakeS3(t)
		fake.put(prompt, "One")
		fake.put(file, "one")
		first, second := testS3Source(t, fake), testS3Source(t, fake)
		lease, entries := collectS3(t, ctx, first, "one")
		fake.put(file, "two")
		theirs, err := second.Begin(ctx, sourceStart{Token: "two", Instance: "another"})
		must(t, err)
		lost, err := claimCollectedSource(ctx, second, theirs, readAll(t, ctx, second))
		if err != nil || len(lost) != 0 {
			t.Fatalf("claim = %+v, %v", lost, err)
		}
		for _, left := range first.Finish(ctx, lease, committed, entries) {
			if left.Why != "changed" {
				t.Errorf("committed %t left %+v", committed, left)
			}
		}
		if claims := second.claimsLeft(t, ctx); len(claims) != 1 {
			t.Errorf("committed %t: claims = %q", committed, claims)
		}
	}
}
