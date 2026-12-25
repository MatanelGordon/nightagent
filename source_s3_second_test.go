package main

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// A claim names its object by ETag and Last-Modified, which has whole seconds.
// It counts only once the second of the object is over: then every later write
// has another time, also one with the same bytes.
func TestS3ClaimSameSecond(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const key = "team/inbox/1a-same.md"
	// open has prompts that were written in the second that is still going on.
	open := func(t *testing.T, names ...string) (*fakeS3, *s3Source, *int, []sourceEntry) {
		t.Helper()
		fake := newFakeS3(t)
		fake.oneSecond = true
		src := testS3Source(t, fake)
		waits := 0
		src.client.wait = func(_ context.Context, d time.Duration) error {
			if d <= 0 || d > time.Second {
				t.Errorf("a wait of %s", d)
			}
			waits++
			fake.pass(time.Second)
			return nil
		}
		for _, name := range names {
			fake.put(name, "Same")
		}
		return fake, src, &waits, readAll(t, ctx, src)
	}
	wantKept := func(t *testing.T, fake *fakeS3, src *s3Source, lease sourceLease, entries []sourceEntry) {
		t.Helper()
		fake.put(key, "Same")
		left := src.Finish(ctx, lease, true, entries)
		if len(left) != 1 || left[0].Why != "changed" || !slices.Equal(fake.keys("team/"), []string{key}) {
			t.Fatalf("left = %+v, objects %q", left, fake.keys(""))
		}
	}

	t.Run("put back in the same second", func(t *testing.T) {
		fake, src, waits, entries := open(t, key)
		lease, lost := claimAll(t, ctx, src, "one", "instance", entries)
		if len(lost) != 0 || *waits != 1 {
			t.Fatalf("lost = %+v after %d waits", lost, *waits)
		}
		wantKept(t, fake, src, lease, entries)
	})
	t.Run("without a Date header", func(t *testing.T) {
		fake, src, waits, entries := open(t, key)
		fake.noDate = true
		lease, lost := claimAll(t, ctx, src, "one", "instance", entries)
		if len(lost) != 0 || *waits != 1 {
			t.Fatalf("lost = %+v after %d waits", lost, *waits)
		}
		wantKept(t, fake, src, lease, entries)
	})
	t.Run("the second ends while the prompt is looked at", func(t *testing.T) {
		// The object can be read before the Date of the same answer is written, so
		// that Date says nothing about a write between the two.
		fake, src, waits, entries := open(t, key)
		fake.before = func(method, at string) {
			if method == "HEAD" && at == key && *waits == 0 {
				fake.pass(time.Second)
			}
		}
		if _, lost := claimAll(t, ctx, src, "one", "instance", entries); len(lost) != 0 || *waits != 1 {
			t.Fatalf("lost = %+v after %d waits", lost, *waits)
		}
	})
	t.Run("an older prompt does not wait", func(t *testing.T) {
		fake, src, waits, entries := open(t, key)
		fake.pass(time.Second)
		if _, lost := claimAll(t, ctx, src, "one", "instance", entries); len(lost) != 0 || *waits != 0 {
			t.Fatalf("lost = %+v after %d waits", lost, *waits)
		}
	})
	t.Run("many prompts wait once", func(t *testing.T) {
		_, src, waits, entries := open(t, key, "team/inbox/1b-two.md", "team/inbox/1c-three.md")
		if _, lost := claimAll(t, ctx, src, "one", "instance", entries); len(entries) != 3 || len(lost) != 0 || *waits != 1 {
			t.Fatalf("lost = %+v of %d after %d waits", lost, len(entries), *waits)
		}
	})
	t.Run("changed during the wait", func(t *testing.T) {
		fake, src, _, entries := open(t, key)
		src.client.wait = func(context.Context, time.Duration) error {
			fake.pass(time.Second)
			fake.put(key, "Same")
			return nil
		}
		if _, lost := claimAll(t, ctx, src, "one", "instance", entries); len(lost) != 1 || !slices.Equal(fake.keys("team/"), []string{key}) {
			t.Fatalf("lost = %+v, objects %q", lost, fake.keys(""))
		}
	})
	t.Run("stopped during the wait", func(t *testing.T) {
		_, src, _, entries := open(t, key)
		stopped, stop := context.WithCancel(ctx)
		src.client.wait = func(waiting context.Context, _ time.Duration) error {
			stop()
			return waitFor(waiting, time.Hour)
		}
		lease, err := src.Begin(ctx, sourceStart{Token: "one", Instance: "instance"})
		must(t, err)
		if _, err = src.Claim(stopped, lease, entries); !errors.Is(err, context.Canceled) {
			t.Fatalf("Claim = %v", err)
		}
		if left := src.Finish(ctx, lease, false, entries); len(left) != 0 || !slices.Equal(src.claimsLeft(t, ctx), nil) {
			t.Fatalf("release left %+v", left)
		}
	})
}

// claimsLeft are the keys of the claims in the bucket.
func (s *s3Source) claimsLeft(t *testing.T, ctx context.Context) []string {
	t.Helper()
	objects, err := s.client.List(ctx, s.claimsPrefix(), "")
	must(t, err)
	var keys []string
	for _, object := range objects {
		keys = append(keys, object.Key)
	}
	return keys
}
