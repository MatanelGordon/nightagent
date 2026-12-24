package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// putAt writes an object with the time it was changed.
func (f *fakeS3) putAt(key, value string, changed time.Time) {
	f.put(key, value)
	f.mu.Lock()
	defer f.mu.Unlock()
	object := f.objects[key]
	object.changed = changed
	f.objects[key] = object
}

// readAll lists the source and reads every free entry, as a start does.
func readAll(t *testing.T, ctx context.Context, src *s3Source) []sourceEntry {
	t.Helper()
	listed, err := src.List(ctx)
	must(t, err)
	var entries []sourceEntry
	for _, item := range listed {
		if item.Held {
			continue
		}
		_, entry, err := src.Read(ctx, item)
		must(t, err)
		entries = append(entries, entry)
	}
	return entries
}

// claimAll begins a start and claims the entries.
func claimAll(t *testing.T, ctx context.Context, src *s3Source, token, instance string, entries []sourceEntry) (sourceLease, []sourceEntry) {
	t.Helper()
	lease, err := src.Begin(ctx, sourceStart{Token: token, Instance: instance})
	must(t, err)
	lost, err := src.Claim(ctx, lease, entries)
	must(t, err)
	return lease, lost
}

// A claim names one object by name, ETag and Last-Modified. A prompt put back
// with the same bytes is another object, and is never removed unrun.
func TestS3ClaimIdentity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const key = "team/inbox/1a-same.md"
	first := time.Date(2026, 12, 23, 22, 0, 0, 250_000_000, time.UTC) // a listing gives the fraction, a header does not
	second := first.Add(time.Hour)

	t.Run("the claim holds the time", func(t *testing.T) {
		fake := newFakeS3(t)
		src := testS3Source(t, fake)
		fake.putAt(key, "Same", first)
		claimAll(t, ctx, src, "one", "instance", readAll(t, ctx, src))
		keys := fake.keys("team/.nightagent/claims/")
		if len(keys) != 1 {
			t.Fatalf("claims = %q", keys)
		}
		body, _, err := src.client.Get(ctx, keys[0], 1<<10)
		must(t, err)
		var claim s3Claim
		must(t, json.Unmarshal(body, &claim))
		if !claim.LastModified.Equal(first.Truncate(time.Second)) {
			t.Fatalf("claim = %s", body)
		}
	})

	t.Run("finish keeps a prompt put back", func(t *testing.T) {
		fake := newFakeS3(t)
		src := testS3Source(t, fake)
		fake.putAt(key, "Same", first)
		entries := readAll(t, ctx, src)
		lease, lost := claimAll(t, ctx, src, "one", "instance", entries)
		if len(lost) != 0 {
			t.Fatalf("lost = %+v", lost)
		}
		fake.putAt(key, "Same", second)
		left := src.Finish(ctx, lease, true, entries)
		if len(left) != 1 || left[0].Why != "changed" || !slices.Equal(fake.keys("team/"), []string{key}) {
			t.Fatalf("left = %+v, objects %q", left, fake.keys(""))
		}
	})

	t.Run("a later start keeps and takes it", func(t *testing.T) {
		fake := newFakeS3(t)
		src := testS3Source(t, fake)
		fake.putAt(key, "Same", first)
		claimAll(t, ctx, src, "one", "instance", readAll(t, ctx, src))
		fake.putAt(key, "Same", second)
		_, err := src.Begin(ctx, sourceStart{Token: "two", Instance: "instance", Committed: map[string]bool{"one": true}})
		must(t, err)
		listed, err := src.List(ctx)
		must(t, err)
		if len(listed) != 1 || listed[0].Held || !slices.Equal(fake.keys("team/"), []string{key}) {
			t.Fatalf("listed = %+v, objects %q", listed, fake.keys(""))
		}
	})
}

// Another NightAgent can take, run and remove a prompt between the moment this
// one read it and the moment it claims it. The claim is free again by then.
func TestS3ClaimAfterAnotherFinished(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fake := newFakeS3(t)
	one, two := testS3Source(t, fake), testS3Source(t, fake)
	fake.put("team/inbox/1a-one.md", "One")
	stale := readAll(t, ctx, two)

	lease, lost := claimAll(t, ctx, one, "one", "one", readAll(t, ctx, one))
	if left := one.Finish(ctx, lease, true, stale); len(lost) != 0 || len(left) != 0 {
		t.Fatalf("lost = %+v, left = %+v", lost, left)
	}
	if _, lost = claimAll(t, ctx, two, "two", "two", stale); len(lost) != 1 {
		t.Fatalf("a prompt that ran was claimed again: lost = %+v", lost)
	}
	if keys := fake.keys(""); len(keys) != 0 {
		t.Fatalf("objects = %q", keys)
	}
}

// The files folder that two waiting prompts share goes with the last of them.
func TestS3ClaimSharedFiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fake := newFakeS3(t)
	src := testS3Source(t, fake)
	fake.put("team/inbox/1a-one.md", "One")
	fake.put("team/inbox/1a-one.txt", "Notes")
	fake.put("team/inbox/1a-one.files/data.txt", "data")
	entries := readAll(t, ctx, src)
	taken := entries[:1]
	lease, _ := claimAll(t, ctx, src, "one", "one", taken)
	if left := src.Finish(ctx, lease, true, taken); len(left) != 0 {
		t.Fatalf("left = %+v", left)
	}
	if _, _, err := src.Read(ctx, taken[0]); !errors.Is(err, errPromptGone) {
		t.Fatalf("the taken prompt is still there: %v", err)
	}
	if got := strings.Join(fake.keys("team/"), " "); got != "team/inbox/1a-one.files/data.txt team/inbox/1a-one.txt" {
		t.Fatalf("objects = %s", got)
	}
}

// A start can give back a prompt and still run the others of the same source.
// When the claim of the one it gave back stays, it has the token of that run.
func TestS3ClaimGivenBackIsNotRemoved(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fake := newFakeS3(t)
	src := testS3Source(t, fake)
	src.client.backoff = func(time.Duration) {}
	fake.put("team/inbox/1a-ran.md", "Ran")
	fake.put("team/inbox/1b-given-back.md", "Given back")
	entries := readAll(t, ctx, src)
	lease, lost := claimAll(t, ctx, src, "one", "instance", entries)
	if len(entries) != 2 || len(lost) != 0 {
		t.Fatalf("entries = %+v, lost = %+v", entries, lost)
	}
	kept := src.claimKey(entries[1])
	fake.mu.Lock()
	fake.failures["DELETE "+kept] = 100
	fake.mu.Unlock()
	if left := src.Finish(ctx, lease, false, entries[1:]); len(left) != 1 || left[0].Why != "claim_kept" {
		t.Fatalf("left = %+v, want a claim that stays", left)
	}
	fake.mu.Lock()
	delete(fake.failures, "DELETE "+kept)
	fake.mu.Unlock()

	_, err := src.Begin(ctx, sourceStart{Token: "two", Instance: "instance",
		Committed: map[string]bool{"one": true}, Took: map[string]map[string]bool{"one": {"1a-ran.md": true}}})
	must(t, err)
	if keys := fake.keys("team/"); !slices.Equal(keys, []string{"team/inbox/1b-given-back.md"}) {
		t.Fatalf("objects = %q, want only the prompt that did not run", keys)
	}
	if free := readAll(t, ctx, src); len(free) != 1 {
		t.Fatalf("free = %+v", free)
	}
}
