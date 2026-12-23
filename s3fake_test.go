package main

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeS3Object struct {
	body    []byte
	etag    string
	changed time.Time
}

type fakeS3 struct {
	t              *testing.T
	server         *httptest.Server
	mu             sync.Mutex
	objects        map[string]fakeS3Object
	requests       []string
	pageSize       int
	ignoreIfNone   bool
	failures       map[string]int
	failureStatus  int
	failureMessage string
	region         string
	dropPutReply   map[string]int
}

func newFakeS3(t *testing.T) *fakeS3 {
	t.Helper()
	fake := &fakeS3{t: t, objects: map[string]fakeS3Object{}, pageSize: 1000, failures: map[string]int{}, failureStatus: http.StatusServiceUnavailable, dropPutReply: map[string]int{}}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.serveHTTP))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeS3) client(t *testing.T) *s3Client {
	t.Helper()
	client, err := newS3Client(s3ClientOptions{
		Endpoint: f.server.URL, Region: "us-east-1", Bucket: "bucket", Addressing: "path",
		Credentials: s3Credentials{AccessKeyID: "test-access", SecretAccessKey: "test-secret", SessionToken: "test-session"},
	})
	must(t, err)
	client.backoff = func(time.Duration) {}
	return client
}

func (f *fakeS3) put(key, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = fakeS3Object{body: []byte(value), etag: s3SHA256([]byte(value))[:32], changed: time.Now().UTC().Truncate(time.Second)}
}

func (f *fakeS3) serveHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.RequestURI)
	key := strings.TrimPrefix(r.URL.Path, "/bucket/")
	failureKey := r.Method + " " + key
	if r.URL.Query().Get("list-type") == "2" {
		failureKey = r.Method + " LIST"
	}
	if f.failures[failureKey] > 0 {
		f.failures[failureKey]--
		if f.region != "" {
			w.Header().Set("X-Amz-Bucket-Region", f.region)
		}
		f.writeError(w, f.failureStatus, "Injected", f.failureMessage)
		return
	}
	if r.URL.Query().Get("list-type") == "2" {
		f.list(w, r)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/bucket/") {
		f.writeError(w, http.StatusNotFound, "NoSuchBucket", "bucket not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		f.get(w, key, false)
	case http.MethodHead:
		f.get(w, key, true)
	case http.MethodPut:
		f.putRequest(w, r, key)
	case http.MethodDelete:
		f.deleteRequest(w, r, key)
	default:
		f.writeError(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "method not allowed")
	}
}

func (f *fakeS3) list(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("prefix")
	delimiter := r.URL.Query().Get("delimiter")
	var keys []string
	common := map[string]bool{}
	for key := range f.objects {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if delimiter != "" {
			rel := strings.TrimPrefix(key, prefix)
			if at := strings.Index(rel, delimiter); at >= 0 {
				common[prefix+rel[:at+len(delimiter)]] = true
				continue
			}
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	start, _ := strconv.Atoi(r.URL.Query().Get("continuation-token"))
	end := start + f.pageSize
	if end > len(keys) {
		end = len(keys)
	}
	result := s3ListResult{Name: "bucket", Prefix: s3Encode(prefix, true), EncodingType: "url", IsTruncated: end < len(keys)}
	for value := range common {
		result.CommonPrefixes = append(result.CommonPrefixes, s3ListPrefix{Prefix: s3Encode(value, true)})
	}
	sort.Slice(result.CommonPrefixes, func(i, j int) bool { return result.CommonPrefixes[i].Prefix < result.CommonPrefixes[j].Prefix })
	for _, key := range keys[start:end] {
		object := f.objects[key]
		result.Contents = append(result.Contents, s3ListObject{Key: s3Encode(key, true), ETag: `"` + object.etag + `"`, Size: int64(len(object.body)), LastModified: object.changed})
	}
	if result.IsTruncated {
		result.NextContinuationToken = strconv.Itoa(end)
	}
	w.Header().Set("Content-Type", "application/xml")
	_ = xml.NewEncoder(w).Encode(result)
}

func (f *fakeS3) get(w http.ResponseWriter, key string, head bool) {
	object, ok := f.objects[key]
	if !ok {
		f.writeError(w, http.StatusNotFound, "NoSuchKey", "object not found")
		return
	}
	w.Header().Set("ETag", `"`+object.etag+`"`)
	w.Header().Set("Last-Modified", object.changed.Format(http.TimeFormat))
	w.Header().Set("Content-Length", strconv.Itoa(len(object.body)))
	if !head {
		_, _ = w.Write(object.body)
	}
}

func (f *fakeS3) putRequest(w http.ResponseWriter, r *http.Request, key string) {
	if _, exists := f.objects[key]; exists && r.Header.Get("If-None-Match") == "*" && !f.ignoreIfNone {
		f.writeError(w, http.StatusPreconditionFailed, "PreconditionFailed", "object exists")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		f.t.Errorf("read request body: %v", err)
		f.writeError(w, http.StatusBadRequest, "InvalidRequest", "body could not be read")
		return
	}
	etag := s3SHA256(body)[:32]
	f.objects[key] = fakeS3Object{body: body, etag: etag, changed: time.Now().UTC().Truncate(time.Second)}
	if f.dropPutReply[key] > 0 {
		f.dropPutReply[key]--
		connection, _, hijackErr := w.(http.Hijacker).Hijack()
		if hijackErr == nil {
			_ = connection.Close()
			return
		}
	}
	w.Header().Set("ETag", `"`+etag+`"`)
}

func (f *fakeS3) deleteRequest(w http.ResponseWriter, r *http.Request, key string) {
	object, exists := f.objects[key]
	if !exists {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if match := strings.Trim(r.Header.Get("If-Match"), `"`); match != "" && match != object.etag {
		f.writeError(w, http.StatusPreconditionFailed, "PreconditionFailed", "etag changed")
		return
	}
	delete(f.objects, key)
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeS3) writeError(w http.ResponseWriter, status int, code, message string) {
	if message == "" {
		message = http.StatusText(status)
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "<Error><Code>%s</Code><Message>%s</Message></Error>", code, message)
}
