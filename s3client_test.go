package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestS3Client(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	t.Run("list pages and encoded names", func(t *testing.T) {
		fake := newFakeS3(t)
		fake.pageSize = 2
		client := fake.client(t)
		names := []string{"space name.md", "plus+.md", "percent%.md", "tilde~.md", "café.md"}
		for _, name := range names {
			_, err := client.Put(ctx, "inbox/"+name, []byte(name), s3PutOptions{})
			must(t, err)
		}
		objects, err := client.List(ctx, "inbox/", "/")
		must(t, err)
		if len(objects) != len(names) {
			t.Fatalf("List returned %d objects: %+v", len(objects), objects)
		}
		got := map[string]bool{}
		for _, object := range objects {
			got[strings.TrimPrefix(object.Key, "inbox/")] = true
		}
		for _, name := range names {
			if !got[name] {
				t.Errorf("List omitted %q: %+v", name, objects)
			}
		}
		joined := strings.Join(fake.requests, "\n")
		for _, encoded := range []string{"space%20name.md", "plus%2B.md", "percent%25.md", "tilde~.md", "caf%C3%A9.md"} {
			if !strings.Contains(joined, encoded) {
				t.Errorf("requests do not contain encoded name %q:\n%s", encoded, joined)
			}
		}
	})

	t.Run("client configuration", func(t *testing.T) {
		for _, endpoint := range []string{"ftp://example.com", "https://user@example.com", "https://example.com/path", "https://example.com?query=1"} {
			if _, err := newS3Client(s3ClientOptions{Endpoint: endpoint}); err == nil {
				t.Errorf("accepted endpoint %q", endpoint)
			}
		}
		if _, err := newS3Client(s3ClientOptions{Endpoint: "https://example.com", CAFile: filepath.Join(t.TempDir(), "missing.pem")}); err == nil {
			t.Fatal("accepted missing CA file")
		}
		badCA := filepath.Join(t.TempDir(), "bad.pem")
		must(t, os.WriteFile(badCA, []byte("not a certificate"), 0600))
		if _, err := newS3Client(s3ClientOptions{Endpoint: "https://example.com", CAFile: badCA}); err == nil {
			t.Fatal("accepted invalid CA file")
		}

		fake := newFakeS3(t)
		client, err := newS3Client(s3ClientOptions{Endpoint: fake.server.URL, Region: "us-east-1", Bucket: "bucket", Addressing: "virtual"})
		must(t, err)
		request, err := client.request(ctx, http.MethodGet, "space key", nil, nil, nil)
		must(t, err)
		wantHost := "bucket." + strings.TrimPrefix(fake.server.URL, "http://")
		if request.URL.Host != wantHost || request.URL.EscapedPath() != "/space%20key" {
			t.Fatalf("virtual request = %s, want host %s", request.URL, wantHost)
		}
		if request.Header.Get("Authorization") != "" || request.Header.Get("X-Amz-Content-Sha256") == "" {
			t.Fatalf("anonymous headers = %v", request.Header)
		}
		transport, ok := client.http.Transport.(*http.Transport)
		if !ok || transport.Proxy != nil || transport.TLSClientConfig.MinVersion != tls.VersionTLS12 {
			t.Fatalf("transport = %#v", client.http.Transport)
		}
		if err := client.http.CheckRedirect(request, nil); err != http.ErrUseLastResponse {
			t.Fatalf("redirect policy = %v", err)
		}
	})

	t.Run("conditional put and delete", func(t *testing.T) {
		fake := newFakeS3(t)
		client := fake.client(t)
		created, err := client.Put(ctx, "inbox/one.md", []byte("one"), s3PutOptions{IfNoneMatch: true})
		must(t, err)
		if _, err = client.Put(ctx, "inbox/one.md", []byte("other"), s3PutOptions{IfNoneMatch: true}); s3Status(err) != http.StatusPreconditionFailed {
			t.Fatalf("second conditional Put = %v", err)
		}
		if err = client.Delete(ctx, "inbox/one.md", "wrong"); s3Status(err) != http.StatusPreconditionFailed {
			t.Fatalf("Delete with wrong ETag = %v", err)
		}
		if err = client.Delete(ctx, "inbox/one.md", created.ETag); err != nil {
			t.Fatalf("Delete = %v", err)
		}
		if err = client.Delete(ctx, "inbox/one.md", ""); err != nil {
			t.Fatalf("second Delete = %v", err)
		}
	})

	t.Run("empty body is not streamed", func(t *testing.T) {
		fake := newFakeS3(t)
		request, err := fake.client(t).request(ctx, http.MethodPut, "", nil, nil, nil)
		must(t, err)
		if request.Body != nil || request.ContentLength != 0 {
			t.Fatalf("empty request has body %T and length %d", request.Body, request.ContentLength)
		}
	})

	t.Run("retries", func(t *testing.T) {
		fake := newFakeS3(t)
		fake.put("inbox/retry.md", "retry")
		fake.failures["GET inbox/retry.md"] = 2
		client := fake.client(t)
		body, _, err := client.Get(ctx, "inbox/retry.md", 1024)
		if err != nil || string(body) != "retry" {
			t.Fatalf("Get after retry = %q, %v", body, err)
		}
		fake.failureStatus = http.StatusConflict
		fake.failures["PUT claims/one"] = 1
		if _, err = client.Put(ctx, "claims/one", []byte("claim"), s3PutOptions{IfNoneMatch: true}); err != nil {
			t.Fatalf("conditional Put after 409 = %v", err)
		}
	})

	t.Run("bounded pages", func(t *testing.T) {
		fake := newFakeS3(t)
		fake.pageSize = 1
		for i := 0; i < 11; i++ {
			fake.put(fmt.Sprintf("inbox/%02d.md", i), "x")
		}
		if _, err := fake.client(t).List(ctx, "inbox/", "/"); err == nil || !strings.Contains(err.Error(), "10 pages") {
			t.Fatalf("long List = %v", err)
		}
	})

	t.Run("errors hide secrets and show region", func(t *testing.T) {
		fake := newFakeS3(t)
		fake.failureStatus = http.StatusForbidden
		fake.failureMessage = "test-access test-secret test-session"
		fake.failures["GET inbox/no.md"] = 1
		client := fake.client(t)
		_, _, err := client.Get(ctx, "inbox/no.md", 1024)
		if err == nil {
			t.Fatal("Get unexpectedly succeeded")
		}
		for _, secret := range []string{"test-access", "test-secret", "test-session"} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error contains %q: %v", secret, err)
			}
		}
		fake.failureStatus = http.StatusMovedPermanently
		fake.failureMessage = "wrong region"
		fake.region = "eu-west-1"
		fake.failures["GET inbox/no.md"] = 1
		_, _, err = client.Get(ctx, "inbox/no.md", 1024)
		if err == nil || !strings.Contains(err.Error(), "set region: eu-west-1") {
			t.Fatalf("wrong-region error = %v", err)
		}
	})
}
