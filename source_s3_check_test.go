package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"
)

// checkNames writes the checks of a source as "reach list!", with ! after one that failed.
func checkNames(health sourceHealth) string {
	var names []string
	for _, check := range health.Checks {
		names = append(names, check.Name+map[bool]string{false: "!"}[check.OK])
	}
	return strings.Join(names, " ")
}

// wantCheck fails unless the checks have these names, OK agrees with them, and
// the only detail holds the text.
func wantCheck(t *testing.T, health sourceHealth, names, detail string) {
	t.Helper()
	if got := checkNames(health); got != names || health.OK == strings.Contains(names, "!") {
		t.Fatalf("checks = %q, ok %t, want %q: %+v", got, health.OK, names, health)
	}
	for _, check := range health.Checks {
		if check.OK != (check.Detail == "") {
			t.Errorf("%s has ok %t and the detail %q", check.Name, check.OK, check.Detail)
		}
		if check.OK {
			continue
		}
		if !strings.Contains(check.Detail, detail) || !strings.HasSuffix(check.Detail, ".") {
			t.Errorf("%s says %q, want a sentence with %q", check.Name, check.Detail, detail)
		}
		for _, secret := range []string{"test-access", "test-secret", "test-session"} {
			if strings.Contains(check.Detail, secret) {
				t.Errorf("%s shows a secret: %q", check.Name, check.Detail)
			}
		}
	}
}

// s3SourceAt is the test source at another endpoint.
func s3SourceAt(t *testing.T, endpoint string, change func(*sourceConfig)) *s3Source {
	t.Helper()
	config := testS3Config(&fakeS3{server: &httptest.Server{URL: endpoint}})
	if change != nil {
		change(&config)
	}
	opened, err := openS3Source(config, sourceEnv{Settings: quietSettings(t, nil), StateDir: t.TempDir()})
	must(t, err)
	src := opened.(*s3Source)
	src.client.backoff = func(time.Duration) {}
	return src
}

func TestS3Check(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	t.Run("passes and leaves nothing", func(t *testing.T) {
		fake := newFakeS3(t)
		fake.put("team/inbox/1a-one.md", "One")
		health := testS3Source(t, fake).Check(ctx)
		wantCheck(t, health, "reach sign_in list write outputs", "")
		if len(health.Warnings) != 0 {
			t.Errorf("warnings = %q", health.Warnings)
		}
		if keys := fake.keys(""); len(keys) != 1 {
			t.Errorf("the check left %q", keys)
		}
	})

	t.Run("no outputs", func(t *testing.T) {
		fake := newFakeS3(t)
		src := s3SourceAt(t, fake.server.URL, func(c *sourceConfig) { c.Fields["outputs"] = "" })
		wantCheck(t, src.Check(ctx), "reach sign_in list write", "")
	})

	t.Run("read only writes nothing", func(t *testing.T) {
		fake := newFakeS3(t)
		src := s3SourceAt(t, fake.server.URL, func(c *sourceConfig) { c.ReadOnly = true })
		health := src.Check(ctx)
		wantCheck(t, health, "reach sign_in list", "")
		if len(health.Warnings) != 1 || !strings.Contains(health.Warnings[0], "not tested") {
			t.Errorf("warnings = %q", health.Warnings)
		}
		for _, request := range fake.requests {
			if !strings.HasPrefix(request, "GET ") && !strings.HasPrefix(request, "HEAD ") {
				t.Errorf("a read-only check sent %s", request)
			}
		}
	})

	t.Run("probes are new objects", func(t *testing.T) {
		fake := newFakeS3(t)
		// The fixed names that earlier versions wrote may be somebody's objects.
		fake.put("team/.nightagent/probe/check", "mine")
		fake.put("team/outputs/.nightagent-check", "mine")
		conditional := map[string]bool{}
		fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPut {
				conditional[r.URL.Path] = r.Header.Get("If-None-Match") == "*"
			}
			fake.serveHTTP(w, r)
		})
		src := testS3Source(t, fake)
		wantCheck(t, src.Check(ctx), "reach sign_in list write outputs", "")
		wantCheck(t, src.Check(ctx), "reach sign_in list write outputs", "")
		if len(conditional) != 4 {
			t.Errorf("two checks wrote %d names, want 4: %v", len(conditional), conditional)
		}
		for path, ok := range conditional {
			if !ok {
				t.Errorf("%s was written without a condition", path)
			}
		}
		if keys := fake.keys(""); fmt.Sprint(keys) != "[team/.nightagent/probe/check team/outputs/.nightagent-check]" {
			t.Errorf("objects after the checks: %q", keys)
		}
	})

	refusals := []struct {
		status             int
		code, want, detail string
	}{
		{403, "InvalidAccessKeyId", "reach sign_in!", "access key ID"},
		{403, "SignatureDoesNotMatch", "reach sign_in!", "secret access key"},
		{403, "RequestTimeTooSkewed", "reach sign_in!", "clock"},
		{400, "ExpiredToken", "reach sign_in!", "expired"},
		{401, "Unauthorized", "reach sign_in!", "refuses this key"},
		{401, "Other", "reach sign_in!", "(Other)"},
		{403, "AccessDenied", "reach sign_in list!", "denied (AccessDenied)"},
		{404, "NoSuchBucket", "reach sign_in list!", "bucket bucket does not exist"},
		{503, "SlowDown", "reach!", "cannot work now (SlowDown)"},
		{400, "test-secret", "reach sign_in list!", "(HTTP 400)"},
	}
	for _, c := range refusals {
		t.Run(fmt.Sprint(c.status, c.code), func(t *testing.T) {
			fake := newFakeS3(t)
			fake.failureMessage = "test-access test-secret"
			fake.fail("GET LIST", 3, c.status, c.code)
			src := testS3Source(t, fake)
			src.client.backoff = func(time.Duration) {}
			wantCheck(t, src.Check(ctx), c.want, c.detail)
		})
	}

	t.Run("another region", func(t *testing.T) {
		fake := newFakeS3(t)
		fake.region = "eu-west-1"
		fake.fail("GET LIST", 1, 301, "PermanentRedirect")
		wantCheck(t, testS3Source(t, fake).Check(ctx), "reach sign_in list!", "Set the region to eu-west-1")
	})

	t.Run("prompts cannot be read", func(t *testing.T) {
		fake := newFakeS3(t)
		fake.put("team/inbox/1a-one.md", "One")
		fake.fail("HEAD team/inbox/1a-one.md", 1, 403, "AccessDenied")
		wantCheck(t, testS3Source(t, fake).Check(ctx), "reach sign_in list!", "not read them")
	})

	t.Run("no permission to write or delete", func(t *testing.T) {
		for method, detail := range map[string]string{"PUT": "may not write", "DELETE": "may not delete"} {
			fake := newFakeS3(t)
			src := testS3Source(t, fake)
			fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == method && strings.Contains(r.URL.Path, "/outputs/") {
					fake.writeError(w, 403, "AccessDenied", "test-secret")
					return
				}
				fake.serveHTTP(w, r)
			})
			wantCheck(t, src.Check(ctx), "reach sign_in list write outputs!", detail)
		}
	})

	t.Run("lost reply to the probe", func(t *testing.T) {
		fake := newFakeS3(t)
		dropped := false
		fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if key := strings.TrimPrefix(r.URL.Path, "/bucket/"); r.Method == http.MethodPut && !dropped {
				dropped = true
				fake.mu.Lock()
				fake.dropPutReply[key] = 1
				fake.mu.Unlock()
			}
			fake.serveHTTP(w, r)
		})
		src := testS3Source(t, fake)
		src.client.backoff = func(time.Duration) {}
		wantCheck(t, src.Check(ctx), "reach sign_in list write outputs", "")
		if keys := fake.keys(""); len(keys) != 0 {
			t.Errorf("the check left %q", keys)
		}
	})

	t.Run("canceled after the probe", func(t *testing.T) {
		fake := newFakeS3(t)
		src := testS3Source(t, fake)
		checkCtx, stop := context.WithCancel(ctx)
		defer stop()
		fake.server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fake.serveHTTP(w, r)
			if r.Method == http.MethodPut {
				stop() // the object is there, whether or not its reply arrives
			}
		})
		if health := src.Check(checkCtx); health.OK {
			t.Fatalf("a stopped check passed: %+v", health)
		}
		if keys := fake.keys(""); len(keys) != 0 {
			t.Errorf("the check left %q", keys)
		}
	})

	t.Run("nobody answers", func(t *testing.T) {
		wantReach := func(src *s3Source, checkCtx context.Context, detail string) {
			t.Helper()
			wantCheck(t, src.Check(checkCtx), "reach!", detail)
		}
		dial := func(src *s3Source, f func(context.Context, string, string) (net.Conn, error)) *s3Source {
			src.client.http.Transport.(*http.Transport).DialContext = f
			return src
		}
		refusing := dial(s3SourceAt(t, "http://storage.example.com:9000", nil), func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		})
		wantReach(refusing, ctx, "storage.example.com:9000 refused the connection")
		unknown := dial(s3SourceAt(t, "http://storage.example.com", nil), func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "storage.example.com", IsNotFound: true}}
		})
		wantReach(unknown, ctx, "cannot be found")
		silent := dial(s3SourceAt(t, "http://storage.example.com", nil), func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			<-dialCtx.Done()
			return nil, dialCtx.Err()
		})
		short, stop := context.WithTimeout(ctx, 20*time.Millisecond)
		defer stop()
		wantReach(silent, short, "did not answer in time")

		secure := httptest.NewUnstartedServer(http.NotFoundHandler())
		secure.Config.ErrorLog = log.New(io.Discard, "", 0)
		secure.StartTLS()
		defer secure.Close()

		wantReach(s3SourceAt(t, secure.URL, nil), ctx, "unknown authority")
		plain := httptest.NewServer(http.NotFoundHandler())
		defer plain.Close()
		wantReach(s3SourceAt(t, strings.Replace(plain.URL, "http://", "https://", 1), nil), ctx, "secure connection")
		wantReach(s3SourceAt(t, plain.URL, nil), ctx, "as an S3 storage does")
		page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<p>Hello")) }))
		defer page.Close()
		wantReach(s3SourceAt(t, page.URL, nil), ctx, "as an S3 storage does")
	})
}
