package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testS3Config(fake *fakeS3) sourceConfig {
	return sourceConfig{
		ID: "bucket", Kind: "s3", Name: "Bucket", Enabled: true, ScheduleByName: true, Snapshot: "move", Timeout: 30 * time.Second,
		Fields: map[string]any{
			"endpoint": fake.server.URL, "region": "us-east-1", "bucket": "bucket", "addressing": "path",
			"prefix": "team/", "inbox": "inbox/", "outputs": "outputs/", "access_key_id": "test-access",
			"secret_access_key": "test-secret", "session_token": "", "ca_file": "", "refresh_interval": time.Minute,
		},
	}
}

func testS3Source(t *testing.T, fake *fakeS3) *s3Source {
	t.Helper()
	s := quietSettings(t, nil)
	opened, err := openS3Source(testS3Config(fake), sourceEnv{Settings: s, StateDir: t.TempDir()})
	must(t, err)
	return opened.(*s3Source)
}

func TestS3Source(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	t.Run("config", func(t *testing.T) {
		kind, ok := sourceKindNamed("s3")
		if !ok || !kind.Remote || kind.Open == nil || kind.Check == nil {
			t.Fatalf("S3 kind = %+v, %t", kind, ok)
		}
		fake := newFakeS3(t)
		config := testS3Config(fake)
		s := quietSettings(t, nil)
		if err := checkS3Source(config, s); err != nil {
			t.Fatalf("valid config: %v", err)
		}
		invalid := []struct {
			key, value string
		}{
			{"endpoint", "ftp://example.com"}, {"endpoint", "https://example.com/path"}, {"bucket", "Bad_Bucket"},
			{"prefix", "/root/"}, {"prefix", "a/../b/"}, {"inbox", ""}, {"inbox", "same/"},
		}
		for _, test := range invalid {
			copy := testS3Config(fake)
			copy.Fields = cloneSourceMap(copy.Fields)
			copy.Fields[test.key] = test.value
			if test.key == "inbox" && test.value == "same/" {
				copy.Fields["outputs"] = "same/child/"
			}
			if err := checkS3Source(copy, s); err == nil || !strings.Contains(err.Error(), "sources.bucket") {
				t.Errorf("%s=%q gave %v", test.key, test.value, err)
			}
		}
		anonymous := testS3Config(fake)
		anonymous.Fields = cloneSourceMap(anonymous.Fields)
		anonymous.Fields["access_key_id"] = ""
		anonymous.Fields["secret_access_key"] = ""
		if err := checkS3Source(anonymous, s); err == nil {
			t.Fatal("writable anonymous source was accepted")
		}
		anonymous.ReadOnly = true
		if err := checkS3Source(anonymous, s); err != nil {
			t.Fatalf("read-only anonymous source: %v", err)
		}
	})

	for _, ignoreConditional := range []bool{false, true} {
		name := map[bool]string{false: "contract", true: "contract without conditional writes"}[ignoreConditional]
		t.Run(name, func(t *testing.T) {
			fake := newFakeS3(t)
			fake.ignoreIfNone = ignoreConditional
			source := testS3Source(t, fake)
			runSourceContract(t, source)
			health := source.Check(ctx)
			if !health.OK {
				t.Fatalf("Check = %+v", health)
			}
			warnings := strings.Join(health.Warnings, " ")
			if ignoreConditional != strings.Contains(warnings, "one NightAgent only") {
				t.Fatalf("conditional warning = %q", warnings)
			}
		})
	}

	t.Run("limits and etags", func(t *testing.T) {
		fake := newFakeS3(t)
		source := testS3Source(t, fake)
		fake.put("team/inbox/empty.md", "")
		fake.put("team/inbox/large.md", strings.Repeat("x", s3MaxPromptBytes+1))
		fake.put("team/inbox/folder/", "not a prompt")
		fake.mu.Lock()
		fake.objects["team/inbox/weak.md"] = fakeS3Object{body: []byte("weak"), etag: `W/"weak"`, changed: time.Now()}
		fake.objects["team/inbox/multipart.md"] = fakeS3Object{body: []byte("parts"), etag: "abc-2", changed: time.Now()}
		fake.mu.Unlock()
		entries, err := source.List(ctx)
		must(t, err)
		byName := map[string]sourceEntry{}
		for _, entry := range entries {
			byName[entry.Name] = entry
		}
		if len(byName) != 4 || byName["weak.md"].Version != `W/"weak"` || byName["multipart.md"].Version != "abc-2" {
			t.Fatalf("entries = %+v", entries)
		}
		raw, _, err := source.Read(ctx, byName["empty.md"])
		if err != nil || len(raw) != 0 {
			t.Fatalf("empty Read = %d bytes, %v", len(raw), err)
		}
		if _, _, err = source.Read(ctx, byName["large.md"]); !errors.Is(err, errS3TooLarge) {
			t.Fatalf("large Read = %v", err)
		}
	})

	t.Run("prompt files stop at count limit", func(t *testing.T) {
		fake := newFakeS3(t)
		fake.pageSize = 1
		source := testS3Source(t, fake)
		source.limits.MaxCount = 2
		for i := 0; i < 10; i++ {
			fake.put(fmt.Sprintf("team/inbox/files.files/%02d.txt", i), "x")
		}
		if _, err := source.ListFiles(ctx, "files.md"); err == nil || !strings.Contains(err.Error(), "more than 2 files") {
			t.Fatalf("ListFiles = %v", err)
		}
		fake.mu.Lock()
		defer fake.mu.Unlock()
		requests := 0
		for _, request := range fake.requests {
			if strings.Contains(request, "prefix=team%2Finbox%2Ffiles.files%2F") {
				requests++
			}
		}
		if requests > 3 {
			t.Fatalf("ListFiles used %d pages past max_count+1", requests)
		}
	})

	t.Run("lost claim reply and sweep", func(t *testing.T) {
		fake := newFakeS3(t)
		source := testS3Source(t, fake)
		must(t, source.Put(ctx, "one.md", []byte("one"), true))
		entries, err := source.List(ctx)
		must(t, err)
		_, entry, err := source.Read(ctx, entries[0])
		must(t, err)
		claimKey := source.claimKey(entry)
		fake.dropPutReply[claimKey] = 1
		lease, err := source.Begin(ctx, sourceStart{Token: "lost", Instance: "instance"})
		must(t, err)
		lost, err := source.Claim(ctx, lease, []sourceEntry{entry})
		if err != nil || len(lost) != 0 {
			t.Fatalf("Claim after lost reply = %+v, %v", lost, err)
		}
		other := testS3Source(t, fake)
		_, err = other.Begin(ctx, sourceStart{Token: "next", Instance: "instance", Committed: map[string]bool{}})
		must(t, err)
		claims, err := other.client.List(ctx, other.claimsPrefix(), "")
		if err != nil || len(claims) != 0 {
			t.Fatalf("unknown-token sweep left claims %+v, %v", claims, err)
		}

		lease, err = source.Begin(ctx, sourceStart{Token: "committed", Instance: "instance"})
		must(t, err)
		lost, err = source.Claim(ctx, lease, []sourceEntry{entry})
		if err != nil || len(lost) != 0 {
			t.Fatalf("second Claim = %+v, %v", lost, err)
		}
		_, err = other.Begin(ctx, sourceStart{Token: "after", Instance: "instance", Committed: map[string]bool{"committed": true}})
		must(t, err)
		if _, _, err = source.Read(ctx, entry); !errors.Is(err, errPromptGone) {
			t.Fatalf("committed-token sweep left prompt: %v", err)
		}
	})

	t.Run("sweep releases a changed prompt", func(t *testing.T) {
		fake := newFakeS3(t)
		source := testS3Source(t, fake)
		must(t, source.Put(ctx, "changed.md", []byte("before"), true))
		entries, err := source.List(ctx)
		must(t, err)
		_, entry, err := source.Read(ctx, entries[0])
		must(t, err)
		lease, err := source.Begin(ctx, sourceStart{Token: "done", Instance: "instance"})
		must(t, err)
		lost, err := source.Claim(ctx, lease, []sourceEntry{entry})
		if err != nil || len(lost) != 0 {
			t.Fatalf("Claim = %+v, %v", lost, err)
		}
		must(t, source.Put(ctx, "changed.md", []byte("after"), true))
		other := testS3Source(t, fake)
		_, err = other.Begin(ctx, sourceStart{Token: "next", Instance: "instance", Committed: map[string]bool{"done": true}})
		must(t, err)
		listed, err := other.List(ctx)
		if err != nil || len(listed) != 1 || listed[0].Held {
			t.Fatalf("changed prompt after sweep = %+v, %v", listed, err)
		}
	})

	t.Run("publish", func(t *testing.T) {
		fake := newFakeS3(t)
		source := testS3Source(t, fake)
		dir := t.TempDir()
		answer := filepath.Join(dir, "answer.md")
		must(t, os.WriteFile(answer, []byte("answer"), 0600))
		must(t, source.Publish(ctx, outputSet{Run: "run", Step: "one.md", Files: []outputFile{{Rel: "results/run/one.md", Path: answer}}}))
		body, _, err := source.client.Get(ctx, "team/outputs/results/run/one.md", 100)
		if err != nil || string(body) != "answer" {
			t.Fatalf("published body = %q, %v", body, err)
		}
	})

	t.Run("prompt files", func(t *testing.T) {
		fake := newFakeS3(t)
		source := testS3Source(t, fake)
		if source.Config().ID != "bucket" {
			t.Fatalf("Config = %+v", source.Config())
		}
		must(t, source.PutFile(ctx, "files.md", "nested/one.txt", strings.NewReader("one"), 3))
		must(t, source.PutFile(ctx, "files.md", "two.txt", strings.NewReader("two"), 3))
		if err := source.PutFile(ctx, "files.md", "large.txt", strings.NewReader("four"), 3); err == nil {
			t.Fatal("oversized PutFile succeeded")
		}
		if err := source.PutFile(ctx, "files.md", "../bad", strings.NewReader("bad"), 3); err == nil {
			t.Fatal("unsafe PutFile succeeded")
		}
		_, err := source.List(ctx)
		must(t, err)
		if !source.HasFiles("files.md") || source.HasFiles("../bad") {
			t.Fatalf("HasFiles files=%t bad=%t", source.HasFiles("files.md"), source.HasFiles("../bad"))
		}
		items, err := source.ListFiles(ctx, "files.md")
		if err != nil || len(items) != 2 {
			t.Fatalf("ListFiles = %+v, %v", items, err)
		}
		copyTo := filepath.Join(t.TempDir(), "copy")
		manifest, err := source.CopyFiles(ctx, "files.md", copyTo, filesLimits{MaxCount: 2, MaxBytes: 6})
		if err != nil || manifest.Count != 2 || manifest.Bytes != 6 || manifest.Digest == "" {
			t.Fatalf("CopyFiles = %+v, %v", manifest, err)
		}
		copied, err := os.ReadFile(filepath.Join(copyTo, "nested", "one.txt"))
		if err != nil || string(copied) != "one" {
			t.Fatalf("copied file = %q, %v", copied, err)
		}
		must(t, source.MoveFiles(ctx, "files.md", "moved.md"))
		items, err = source.ListFiles(ctx, "files.md")
		if err != nil || len(items) != 0 {
			t.Fatalf("old files after move = %+v, %v", items, err)
		}
		must(t, source.PutFile(ctx, "occupied.md", "existing.txt", strings.NewReader("x"), 1))
		if err = source.MoveFiles(ctx, "moved.md", "occupied.md"); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("MoveFiles onto existing folder = %v", err)
		}
		must(t, source.RemoveFiles(ctx, "moved.md", "nested/one.txt"))
		must(t, source.RemoveFiles(ctx, "moved.md", ""))
		items, err = source.ListFiles(ctx, "moved.md")
		if err != nil || len(items) != 0 {
			t.Fatalf("files after remove = %+v, %v", items, err)
		}
	})

	t.Run("malformed claims and keep snapshot", func(t *testing.T) {
		fake := newFakeS3(t)
		source := testS3Source(t, fake)
		must(t, source.Put(ctx, "held.md", []byte("held"), true))
		entries, err := source.List(ctx)
		must(t, err)
		_, entry, err := source.Read(ctx, entries[0])
		must(t, err)
		fake.put(source.claimKey(entry), "not-json")
		_, err = source.Begin(ctx, sourceStart{Token: "next", Instance: "other"})
		must(t, err)
		entries, err = source.List(ctx)
		if err != nil || len(entries) != 1 || !entries[0].Held {
			t.Fatalf("malformed claim hold = %+v, %v", entries, err)
		}
		if _, err = source.Claim(ctx, sourceLease{}, entries); err == nil {
			t.Fatal("Claim accepted an invalid lease")
		}
		if left := source.Finish(ctx, sourceLease{}, true, entries); len(left) != 1 || left[0].Why != "claim_kept" {
			t.Fatalf("Finish with invalid lease = %+v", left)
		}

		fake = newFakeS3(t)
		source = testS3Source(t, fake)
		source.config.Snapshot = "copy"
		must(t, source.Put(ctx, "kept.md", []byte("kept"), true))
		entries, err = source.List(ctx)
		must(t, err)
		_, entry, err = source.Read(ctx, entries[0])
		must(t, err)
		lease, err := source.Begin(ctx, sourceStart{Token: "keep", Instance: "one"})
		must(t, err)
		lost, err := source.Claim(ctx, lease, []sourceEntry{entry})
		if err != nil || len(lost) != 0 {
			t.Fatalf("Claim = %+v, %v", lost, err)
		}
		if left := source.Finish(ctx, lease, true, []sourceEntry{entry}); len(left) != 0 {
			t.Fatalf("Finish keep = %+v", left)
		}
		if _, _, err = source.Read(ctx, entry); err != nil {
			t.Fatalf("keep snapshot removed prompt: %v", err)
		}
	})
}

func TestS3TwoInstances(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fake := newFakeS3(t)
	one := testS3Source(t, fake)
	two := testS3Source(t, fake)
	for i := 0; i < 20; i++ {
		must(t, one.Put(ctx, fmt.Sprintf("%02d.md", i), []byte(fmt.Sprintf("prompt %d", i)), true))
	}
	listed, err := one.List(ctx)
	must(t, err)
	entries := make([]sourceEntry, len(listed))
	for i, item := range listed {
		_, entries[i], err = one.Read(ctx, item)
		must(t, err)
	}
	leaseOne, err := one.Begin(ctx, sourceStart{Token: "one", Instance: "one"})
	must(t, err)
	leaseTwo, err := two.Begin(ctx, sourceStart{Token: "two", Instance: "two"})
	must(t, err)
	var lostOne, lostTwo []sourceEntry
	var errOne, errTwo error
	var wait sync.WaitGroup
	wait.Add(2)
	go func() { defer wait.Done(); lostOne, errOne = one.Claim(ctx, leaseOne, entries) }()
	go func() { defer wait.Done(); lostTwo, errTwo = two.Claim(ctx, leaseTwo, entries) }()
	wait.Wait()
	if errOne != nil || errTwo != nil {
		t.Fatalf("claims failed: %v, %v", errOne, errTwo)
	}
	lostByOne, lostByTwo := map[string]bool{}, map[string]bool{}
	for _, entry := range lostOne {
		lostByOne[entry.Name] = true
	}
	for _, entry := range lostTwo {
		lostByTwo[entry.Name] = true
	}
	for _, entry := range entries {
		if lostByOne[entry.Name] == lostByTwo[entry.Name] {
			t.Errorf("%s was claimed by both or neither: lost one=%t two=%t", entry.Name, lostByOne[entry.Name], lostByTwo[entry.Name])
		}
	}
	if left := one.Finish(ctx, leaseOne, false, entries); len(left) != 0 {
		t.Fatalf("first release left %+v", left)
	}
	if left := two.Finish(ctx, leaseTwo, false, entries); len(left) != 0 {
		t.Fatalf("second release left %+v", left)
	}
}
