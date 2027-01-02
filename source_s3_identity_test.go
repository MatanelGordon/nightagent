package main

import (
	"context"
	"slices"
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

// A prompt that cannot be read now is not compared, so it stays claimed.
func TestS3IdentityReadFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fake, src := identityS3(t, ctx)
	before := fake.keys("")
	fake.fail("GET team/inbox/"+identityName, 100, 500, "InternalError")
	_, err := src.Begin(ctx, identityStart(digest([]byte("B"))))
	must(t, err)
	listed, err := src.List(ctx)
	must(t, err)
	if len(listed) != 1 || !listed[0].Held || !slices.Equal(fake.keys(""), before) {
		t.Fatalf("listed = %+v, objects %q", listed, fake.keys(""))
	}
}
