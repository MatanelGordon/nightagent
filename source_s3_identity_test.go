package main

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// identityS3 is an S3 source with a claim of the run "night" on the text "B".
func identityS3(t *testing.T, ctx context.Context) (*fakeS3, *s3Source) {
	t.Helper()
	fake := newFakeS3(t)
	fake.put("team/inbox/"+identityName, "B")
	src := testS3Source(t, fake)
	if _, lost := claimAll(t, ctx, src, "night", "instance", readAll(t, ctx, src)); len(lost) != 0 {
		t.Fatalf("lost = %+v", lost)
	}
	return fake, src
}

func TestS3IdentityOlderTextRan(t *testing.T) {
	older, same := digest([]byte("A")), digest([]byte("B"))
	for _, test := range []struct {
		name  string
		texts []string
		stays bool
	}{
		{"only an older text ran", []string{older}, true},
		{"both texts ran", []string{older, same}, false},
		{"the run did not record its text", []string{""}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			fake, src := identityS3(t, ctx)
			_, err := src.Begin(ctx, identityStart(test.texts...))
			must(t, err)
			var want []string
			if test.stays {
				want = []string{"team/inbox/" + identityName}
			}
			if keys := fake.keys(""); !slices.Equal(keys, want) {
				t.Fatalf("objects = %q, want %q", keys, want)
			}
			listed, err := src.List(ctx)
			must(t, err)
			if test.stays && (len(listed) != 1 || listed[0].Held) {
				t.Fatalf("listed = %+v, want the prompt free", listed)
			}
		})
	}
}

// s3BeginKeys begins a start after the run "night" took this text, and gives the
// objects that are left. Begin may not read the prompt for that.
func s3BeginKeys(t *testing.T, ctx context.Context, fake *fakeS3, src *s3Source, text string) []string {
	t.Helper()
	fake.mu.Lock()
	before := len(fake.requests)
	fake.mu.Unlock()
	_, err := src.Begin(ctx, identityStart(digest([]byte(text))))
	must(t, err)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for _, request := range fake.requests[before:] {
		if strings.HasPrefix(request, "GET /bucket/team/inbox/") {
			t.Errorf("Begin read the prompt: %s", request)
		}
	}
	return slices.Sorted(maps.Keys(fake.objects))
}

// The claim has the digest of its text, so Begin decides without the prompt.
func TestS3IdentityClaimHasTheDigest(t *testing.T) {
	const prompt, file = "team/inbox/" + identityName, "team/inbox/1a-work.files/data.txt"
	for _, test := range []struct {
		name, ran string
		change    func(t *testing.T, fake *fakeS3, claim string)
		want      []string
	}{
		{"its text ran", "B", func(*testing.T, *fakeS3, string) {}, nil},
		{"another text ran", "A", func(*testing.T, *fakeS3, string) {}, []string{file, prompt}},
		{"another text ran and the prompt is gone", "A", func(_ *testing.T, fake *fakeS3, _ string) { fake.drop(prompt) }, []string{file}},
		{"its text ran and the prompt is gone", "B", func(_ *testing.T, fake *fakeS3, _ string) { fake.drop(prompt) }, nil},
		{"an object over the limit replaced it", "B", func(_ *testing.T, fake *fakeS3, _ string) {
			fake.put(prompt, strings.Repeat("x", s3MaxPromptBytes+1))
		}, []string{file, prompt}},
		{"the claim is of an older release", "A", func(t *testing.T, fake *fakeS3, claim string) {
			var record map[string]any
			must(t, json.Unmarshal(fake.object(claim), &record))
			delete(record, "digest")
			raw, err := json.Marshal(record)
			must(t, err)
			fake.put(claim, string(raw))
		}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			fake := newFakeS3(t)
			fake.put(prompt, "B")
			fake.put(file, "data")
			src := testS3Source(t, fake)
			if _, lost := claimAll(t, ctx, src, "night", "instance", readAll(t, ctx, src)); len(lost) != 0 {
				t.Fatalf("lost = %+v", lost)
			}
			claims := fake.keys("team/.nightagent/claims/")
			if len(claims) != 1 || !strings.Contains(string(fake.object(claims[0])), `"digest":"`+digest([]byte("B"))+`"`) {
				t.Errorf("the claim has no digest: %q", fake.all("team/.nightagent/claims/"))
			}
			test.change(t, fake, claims[0])
			if keys := s3BeginKeys(t, ctx, fake, src, test.ran); !slices.Equal(keys, test.want) {
				t.Fatalf("objects = %q, want %q", keys, test.want)
			}
		})
	}
}

// A prompt that cannot be looked at now is not deleted, so it stays claimed.
func TestS3IdentityLookFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fake, src := identityS3(t, ctx)
	before := fake.keys("")
	fake.fail("HEAD team/inbox/"+identityName, 100, 500, "InternalError")
	_, err := src.Begin(ctx, identityStart(digest([]byte("B"))))
	must(t, err)
	listed, err := src.List(ctx)
	must(t, err)
	if len(listed) != 1 || !listed[0].Held || !slices.Equal(fake.keys(""), before) {
		t.Fatalf("listed = %+v, objects %q", listed, fake.keys(""))
	}
}
