package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func queueJSON(t *testing.T, response *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var answer map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil {
		t.Fatalf("answer %d is not JSON: %v\n%s", response.Code, err, response.Body)
	}
	return answer
}

func queueWant(t *testing.T, response *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	answer := queueJSON(t, response)
	if response.Code != status || code != "" && answer["code"] != code {
		t.Fatalf("answered %d %s, want %d %s: %s", response.Code, answer["code"], status, code, response.Body)
	}
	return answer
}

func queuePost(t *testing.T, e *engine, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	response := queueCall(t, e, http.MethodPost, "/api/queue", body)
	return response, queueJSON(t, response)
}

func queuePostedID(t *testing.T, response *httptest.ResponseRecorder, answer map[string]any) string {
	t.Helper()
	if response.Code != http.StatusCreated {
		t.Fatalf("post answered %d: %s", response.Code, response.Body)
	}
	entry, ok := answer["entry"].(map[string]any)
	if !ok || fmt.Sprint(entry["id"]) == "" {
		t.Fatalf("post has no entry: %v", answer)
	}
	return fmt.Sprint(entry["id"])
}

func queueUpload(name, content, tail string) string {
	return fmt.Sprintf(`{"name":%q,"content":%q,%s}`, name, content, tail)
}

func TestQueueAPI(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T)
	}{
		{"routes", testQueueAPIRoutes}, {"origins", testQueueAPIOrigins}, {"limits", testQueueAPILimits},
		{"after", testQueueAPIAfter}, {"labels", testQueueAPILabels}, {"race", testQueueAPIRace},
		{"source changed", testQueueAPISourceChanged}, {"waiting file", testQueueAPIWaitingFile},
		{"names", testQueueAPINames}, {"invalid", testQueueAPIInvalid}, {"history", testQueueAPIHistory},
		{"many", testQueueAPILimits}, {"waiting", testQueueAPIWaiting}, {"import", testQueueAPIImport},
		{"errors", testQueueAPIErrors}, {"raw bytes", testQueueAPIRawBytes}, {"put", testQueueAPIPutKeepsLinks},
		{"timestamps", testQueueAPITimestamps}, {"staged folder", testQueueAPIStagedFolder},
	}
	for _, test := range tests {
		t.Run(test.name, test.run)
	}
}

func testQueueAPIRoutes(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)

	list := queueCall(t, e, http.MethodGet, "/api/queue", "")
	answer := queueWant(t, list, http.StatusOK, "")
	if list.Header().Get("ETag") == "" || answer["revision"] == "" || len(answer["chains"].([]any)) != 0 || len(answer["entries"].([]any)) != 0 || answer["issue"] != nil {
		t.Fatalf("empty queue: headers %v, answer %v", list.Header(), answer)
	}
	byName := answer["by_name"].(map[string]any)
	if byName["source"] != "" || byName["waiting"] != float64(0) {
		t.Fatalf("by_name: %v", byName)
	}

	created, body := queuePost(t, e, queueUpload("one.md", "One\r\n", `"new_chain":true`))
	id := queuePostedID(t, created, body)
	if created.Header().Get("ETag") == "" || body["queue"] == nil {
		t.Fatalf("created without queue metadata: %v", body)
	}
	detail := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue/"+id, ""), http.StatusOK, "")
	if detail["content"] != "One\r\n" || detail["utf8"] != true || detail["digest"] == "" || detail["options"] == nil {
		t.Fatalf("detail: %v", detail)
	}
	raw := queueCall(t, e, http.MethodGet, "/api/queue/"+id+"/raw", "")
	if raw.Code != http.StatusOK || raw.Body.String() != "One\r\n" || raw.Header().Get("Content-Type") != "text/markdown; charset=utf-8" || !strings.Contains(raw.Header().Get("Content-Disposition"), "one.md") {
		t.Fatalf("raw: %d %v %q", raw.Code, raw.Header(), raw.Body.String())
	}

	changed := queueCall(t, e, http.MethodPut, "/api/queue/"+id, `{"name":"renamed.md","content":"Changed"}`)
	changedBody := queueWant(t, changed, http.StatusOK, "")
	if changedBody["name"] != "renamed.md" || changedBody["content"] != nil {
		t.Fatalf("changed entry: %v", changedBody)
	}
	removed := queueCall(t, e, http.MethodDelete, "/api/queue/"+id, `{}`)
	removedBody := queueWant(t, removed, http.StatusOK, "")
	if len(removedBody["entries"].([]any)) != 0 || removed.Header().Get("ETag") == "" {
		t.Fatalf("removed queue: %v", removedBody)
	}
	queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue/"+id, ""), http.StatusNotFound, "not_found")

	for _, test := range []struct {
		method, path, allow string
	}{
		{http.MethodPut, "/api/queue", "GET,POST"},
		{http.MethodPost, "/api/queue/waiting", "GET"},
		{http.MethodGet, "/api/queue/import", "POST"},
		{http.MethodGet, "/api/queue/drafts", "POST"},
		{http.MethodPost, "/api/queue/" + id + "/raw", "GET"},
	} {
		response := queueCall(t, e, test.method, test.path, `{}`)
		queueWant(t, response, http.StatusMethodNotAllowed, "method_not_allowed")
		for _, method := range strings.Split(test.allow, ",") {
			if !slices.Contains(response.Header().Values("Allow"), method) {
				t.Errorf("%s %s Allow = %q, missing %s", test.method, test.path, response.Header().Values("Allow"), method)
			}
		}
	}
	queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue/no/such", ""), http.StatusNotFound, "not_found")
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{`), http.StatusBadRequest, "invalid_request")
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"content":"x","name":"x.md","new_chain":true,"extra":1}`), http.StatusBadRequest, "invalid_request")

	plain := send(e, http.MethodPost, "/api/queue", `{}`, func(req *http.Request) { req.Header.Set("Content-Type", "text/plain") })
	if plain.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("plain content type answered %d", plain.Code)
	}
	cross := send(e, http.MethodPost, "/api/queue", `{}`, func(req *http.Request) { req.Header.Set("Sec-Fetch-Site", "cross-site") })
	if cross.Code != http.StatusForbidden {
		t.Fatalf("cross-site answered %d", cross.Code)
	}
	auth := idleEngine(t, quietSettings(t, func(c config) {
		c["server"]["username"], c["server"]["password"] = "operator", "secret"
	}))
	if denied := send(auth, http.MethodGet, "/api/queue", "", nil); denied.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password answered %d", denied.Code)
	}
}

func testQueueAPIOrigins(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	e := idleEngine(t, s)
	scheduleFile(t, s, "waiting.md", "Waiting")

	dry, dryBody := queuePost(t, e, `{"file":"waiting.md","source":"","new_chain":true,"dry_run":true}`)
	if dry.Code != http.StatusOK || dryBody["entry"].(map[string]any)["from"] != "source" || len(dryBody["queue"].(map[string]any)["entries"].([]any)) != 1 || len(e.queue.Entries) != 0 {
		t.Fatalf("dry run changed the queue or gave the wrong preview: %d %v", dry.Code, dryBody)
	}

	upload, uploadBody := queuePost(t, e, queueUpload("upload.md", "Upload", `"new_chain":true`))
	uploadID := queuePostedID(t, upload, uploadBody)
	source, sourceBody := queuePost(t, e, `{"file":"waiting.md","source":"","after":["`+uploadID+`"]}`)
	queuePostedID(t, source, sourceBody)
	entry := sourceBody["entry"].(map[string]any)
	if entry["from"] != "source" || entry["file"] != "waiting.md" || entry["name"] != "waiting.md" {
		t.Fatalf("source origin: %v", entry)
	}

	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"source":"","new_chain":true}`), http.StatusBadRequest, "invalid_request")
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"name":"two.md","content":"x","file":"waiting.md","new_chain":true}`), http.StatusBadRequest, "invalid_request")
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"name":"empty.md","content":"","new_chain":true}`), http.StatusUnprocessableEntity, "invalid_prompt")
}

func testQueueAPIAfter(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	one, oneBody := queuePost(t, e, queueUpload("one.md", "One", `"new_chain":true`))
	oneID := queuePostedID(t, one, oneBody)
	two, twoBody := queuePost(t, e, queueUpload("two.md", "Two", `"after":["`+oneID+`"]`))
	queuePostedID(t, two, twoBody)

	for name, body := range map[string]string{
		"both":      queueUpload("both.md", "Both", `"new_chain":true,"after":["2a"]`),
		"neither":   queueUpload("neither.md", "Neither", `"dry_run":false`),
		"empty":     queueUpload("empty-after.md", "Empty", `"after":[]`),
		"duplicate": queueUpload("duplicate.md", "Duplicate", `"after":["2a","2a"]`),
	} {
		t.Run(name, func(t *testing.T) {
			queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", body), http.StatusBadRequest, "invalid_request")
		})
	}
	used := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("used.md", "Used", `"after":["`+oneID+`"]`)), http.StatusCreated, "")
	if label := used["entry"].(map[string]any)["label"]; label != "2b" {
		t.Fatalf("a second prompt behind one is %v", label)
	}
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("unknown.md", "Unknown", `"after":["9z"]`)), http.StatusConflict, "unknown_step")
}

func testQueueAPILabels(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	one, oneBody := queuePost(t, e, queueUpload("one.md", "One", `"new_chain":true`))
	oneID := queuePostedID(t, one, oneBody)
	two, twoBody := queuePost(t, e, queueUpload("two.md", "Two", `"after":["1a"]`))
	twoID := queuePostedID(t, two, twoBody)
	oldTag := two.Header().Get("ETag")
	queueWant(t, queueCall(t, e, http.MethodDelete, "/api/queue/"+oneID, `{}`), http.StatusOK, "")

	stale := httptest.NewRequest(http.MethodPost, "/api/queue", strings.NewReader(queueUpload("stale.md", "Stale", `"after":["2a"]`)))
	stale.Header.Set("Content-Type", "application/json")
	stale.Header.Set("If-Match", oldTag)
	staleAnswer := httptest.NewRecorder()
	e.handler().ServeHTTP(staleAnswer, stale)
	queueWant(t, staleAnswer, http.StatusPreconditionFailed, "queue_changed")

	current, currentBody := queuePost(t, e, queueUpload("current.md", "Current", `"after":["1a"]`))
	queuePostedID(t, current, currentBody)
	if after := currentBody["entry"].(map[string]any)["after"].([]any); len(after) != 1 || after[0] != twoID {
		t.Fatalf("current label resolved to %v, want %s", after, twoID)
	}

	bad := httptest.NewRequest(http.MethodPut, "/api/queue/"+twoID, strings.NewReader(`{"name":"bad.md"}`))
	bad.Header.Set("Content-Type", "application/json")
	bad.Header.Set("If-Match", "stale")
	badAnswer := httptest.NewRecorder()
	e.handler().ServeHTTP(badAnswer, bad)
	queueWant(t, badAnswer, http.StatusBadRequest, "invalid_request")
}

func testQueueAPILimits(t *testing.T) {
	t.Run("parents", func(t *testing.T) {
		makeEngine := func(t *testing.T) (*engine, []string) {
			e := idleEngine(t, quietSettings(t, nil))
			var refs []string
			for n := 0; n < 27; n++ {
				entry := queueTestEntry(n+1, fmt.Sprintf("parent-%d.md", n), fmt.Sprintf("c%d", n))
				e.queue.Chains = append(e.queue.Chains, entry.Chain)
				e.queue.Entries = append(e.queue.Entries, entry)
				refs = append(refs, entry.ID)
			}
			return e, refs
		}
		e, refs := makeEngine(t)
		parents, _ := json.Marshal(refs[:26])
		response, body := queuePost(t, e, fmt.Sprintf(`{"name":"join.md","content":"Join","after":%s}`, parents))
		queuePostedID(t, response, body)
		e2, refs := makeEngine(t)
		parents, _ = json.Marshal(refs)
		queueWant(t, queueCall(t, e2, http.MethodPost, "/api/queue", fmt.Sprintf(`{"name":"join.md","content":"Join","after":%s}`, parents)), http.StatusBadRequest, "invalid_request")
	})

	t.Run("full and many", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		q := &queueState{Revision: newQueueRevision(), Chains: []string{"a"}}
		for n := 0; n < queueMaxEntries; n++ {
			q.Entries = append(q.Entries, queueTestEntry(n+1, fmt.Sprintf("%04d.md", n), "a"))
		}
		e.queue = q
		many := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")
		if len(many["entries"].([]any)) != queueMaxEntries {
			t.Fatalf("listed %d entries", len(many["entries"].([]any)))
		}
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("overflow.md", "Overflow", `"new_chain":true`)), http.StatusConflict, "queue_full")
	})

	t.Run("request and prompt bytes", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("huge.md", strings.Repeat("x", maxRequestBytes), `"new_chain":true`)), http.StatusRequestEntityTooLarge, "too_large")
		scheduleFile(t, e.s, "huge.md", strings.Repeat("x", maxRequestBytes+1))
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"file":"huge.md","new_chain":true}`), http.StatusRequestEntityTooLarge, "too_large")
	})
}

func testQueueAPIRace(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	root, body := queuePost(t, e, queueUpload("root.md", "Root", `"new_chain":true`))
	id := queuePostedID(t, root, body)
	start := make(chan struct{})
	codes := make([]int, 2)
	answers := make([]map[string]any, 2)
	var wg sync.WaitGroup
	for n := range codes {
		n := n
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			body := queueUpload(fmt.Sprintf("child-%d.md", n), "Child", `"after":["`+id+`"]`)
			request := httptest.NewRequest(http.MethodPost, "/api/queue", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			e.handler().ServeHTTP(response, request)
			codes[n] = response.Code
			_ = json.Unmarshal(response.Body.Bytes(), &answers[n])
		}()
	}
	close(start)
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{http.StatusCreated, http.StatusCreated}) {
		t.Fatalf("concurrent posts answered %v: %v", codes, answers)
	}
	labels := []string{}
	for _, answer := range answers {
		labels = append(labels, fmt.Sprint(answer["entry"].(map[string]any)["label"]))
	}
	slices.Sort(labels)
	if !slices.Equal(labels, []string{"2a", "2b"}) {
		t.Fatalf("both prompts behind the root are %v", labels)
	}
}

func testQueueAPISourceChanged(t *testing.T) {
	for _, change := range []string{"edited", "deleted"} {
		t.Run(change, func(t *testing.T) {
			s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
			e := idleEngine(t, s)
			original := "Original\r\nbytes"
			scheduleFile(t, s, "source.md", original)
			response, body := queuePost(t, e, `{"file":"source.md","new_chain":true}`)
			queuePostedID(t, response, body)
			if change == "edited" {
				scheduleFile(t, s, "source.md", "Different")
			} else {
				must(t, os.Remove(filepath.Join(s.folder("inbox"), "source.md")))
			}
			r := startQueuedNight(t, e)
			archived, err := os.ReadFile(filepath.Join(s.folder("archive"), r.ID, "source.md"))
			if err != nil || string(archived) != original {
				t.Fatalf("archived %q (%v), want scheduled bytes", archived, err)
			}
		})
	}

	t.Run("while it is read", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		e := idleEngine(t, s)
		path := filepath.Join(s.folder("inbox"), "edited.md")
		scheduleFile(t, s, "edited.md", "First version, the whole of it\n")
		read := readWaitingFile
		t.Cleanup(func() { readWaitingFile = read })
		// An editor writes the same file in place while the first half is read.
		readWaitingFile = func(r io.Reader) ([]byte, error) {
			first := make([]byte, 14)
			if _, err := io.ReadFull(r, first); err != nil {
				return nil, err
			}
			must(t, os.WriteFile(path, []byte("Second version, saved over the first one meanwhile\n"), 0600))
			rest, err := io.ReadAll(r)
			return append(first, rest...), err
		}
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"file":"edited.md","new_chain":true}`), http.StatusBadRequest, "invalid_request")
		if len(e.queue.Entries) != 0 {
			t.Fatalf("a torn read was queued: %+v", e.queue.Entries)
		}
		readWaitingFile = read
		response, body := queuePost(t, e, `{"file":"edited.md","new_chain":true}`)
		queuePostedID(t, response, body)
	})
}

func testQueueAPIWaitingFile(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	inbox := s.folder("inbox")
	scheduleFile(t, s, "target.md", "Target")
	must(t, os.Symlink(filepath.Join(inbox, "target.md"), filepath.Join(inbox, "link.md")))
	must(t, os.Mkdir(filepath.Join(inbox, "folder.md"), 0700))
	must(t, syscall.Mkfifo(filepath.Join(inbox, "pipe.md"), 0600))
	scheduleFile(t, s, "large.md", strings.Repeat("x", maxRequestBytes+1))

	for _, name := range []string{"link.md", "folder.md", "pipe.md"} {
		t.Run(name, func(t *testing.T) {
			queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", fmt.Sprintf(`{"file":%q,"new_chain":true}`, name)), http.StatusBadRequest, "invalid_request")
		})
	}
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"file":"large.md","new_chain":true}`), http.StatusRequestEntityTooLarge, "too_large")
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"file":"missing.md","new_chain":true}`), http.StatusNotFound, "not_found")
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", `{"file":"../target.md","new_chain":true}`), http.StatusBadRequest, "invalid_request")
}

func testQueueAPINames(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	for _, name := range []string{"../bad.md", "..", ".hidden.md", "bad.txt", "folder/bad.md", strings.Repeat("x", 198) + ".md"} {
		t.Run(name, func(t *testing.T) {
			queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload(name, "Body", `"new_chain":true`)), http.StatusBadRequest, "invalid_request")
		})
	}
	first, firstBody := queuePost(t, e, queueUpload("same.md", "First", `"new_chain":true`))
	queuePostedID(t, first, firstBody)
	issue := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("same.md", "Second", `"new_chain":true`)), http.StatusConflict, "name_taken")
	if issue["fields"].(map[string]any)["name"] == nil {
		t.Fatalf("name_taken has no name field: %v", issue)
	}
	// A case-insensitive file system keeps these as one file, and their answers would all be same.md.
	for _, variant := range []string{"SAME.MD", "Same.md", "same.MD"} {
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload(variant, "Variant", `"new_chain":true`)), http.StatusConflict, "name_taken")
	}
	other, otherBody := queuePost(t, e, queueUpload("other.md", "Other", `"new_chain":true`))
	otherID := queuePostedID(t, other, otherBody)
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+otherID, `{"name":"Same.md"}`), http.StatusConflict, "name_taken")
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+otherID, `{"name":"Other.md"}`), http.StatusOK, "")
}

func testQueueAPIInvalid(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	invalid := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("invalid.md", "---\nunknown: true\n---\nBody", `"new_chain":true`)), http.StatusUnprocessableEntity, "invalid_prompt")
	if len(invalid["fields"].(map[string]any)) == 0 {
		t.Fatalf("invalid prompt has no fields: %v", invalid)
	}
	accepted, body := queuePost(t, e, queueUpload("repo.md", "---\nrepo: old\n---\nBody", `"new_chain":true`))
	queuePostedID(t, accepted, body)

	first, firstBody := queuePost(t, e, queueUpload("first.md", "First", `"new_chain":true`))
	firstID := queuePostedID(t, first, firstBody)
	second, secondBody := queuePost(t, e, queueUpload("second.md", "Second", `"new_chain":true`))
	secondID := queuePostedID(t, second, secondBody)
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+secondID, `{"name":"first.md"}`), http.StatusConflict, "name_taken")
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+firstID, `{"content":""}`), http.StatusUnprocessableEntity, "invalid_prompt")
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+firstID, `{}`), http.StatusBadRequest, "invalid_request")
}

func testQueueAPIWaiting(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	scheduleFile(t, s, "1a-good.md", "# Good\nBody")
	scheduleFile(t, s, "01a-duplicate.md", "Duplicate")
	scheduleFile(t, s, "bad.md", "---\nunknown: true\n---\nBad")
	scheduleFile(t, s, "notes.txt", "Not markdown")
	response, body := queuePost(t, e, `{"file":"1a-good.md","new_chain":true}`)
	queuePostedID(t, response, body)

	waiting := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue/waiting", ""), http.StatusOK, "")
	items := waiting["items"].([]any)
	if waiting["source"] != "" || waiting["by_name"] != true || len(items) != 3 {
		t.Fatalf("waiting list: %v", waiting)
	}
	byName := map[string]map[string]any{}
	for _, item := range items {
		entry := item.(map[string]any)
		byName[fmt.Sprint(entry["name"])] = entry
	}
	if byName["1a-good.md"]["queued"] != true || byName["1a-good.md"]["title"] != "Good" || byName["1a-good.md"]["modified"] == nil {
		t.Fatalf("good waiting item: %v", byName["1a-good.md"])
	}
	if byName["1a-good.md"]["issue"] == "" || byName["01a-duplicate.md"]["issue"] == "" || byName["bad.md"]["issue"] == "" {
		t.Fatalf("waiting issues: %v", byName)
	}
}

func testQueueAPIImport(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		scheduleFile(t, s, "1a-one.md", "One")
		scheduleFile(t, s, "2a-two.md", "Two")
		response := queueCall(t, e, http.MethodPost, "/api/queue/import", `{"source":""}`)
		body := queueWant(t, response, http.StatusOK, "")
		if len(body["entries"].([]any)) != 2 || len(body["queue"].(map[string]any)["entries"].([]any)) != 2 || response.Header().Get("ETag") == "" {
			t.Fatalf("import: %v", body)
		}
		again := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue/import", `{"source":""}`), http.StatusOK, "")
		if len(again["entries"].([]any)) != 0 {
			t.Fatalf("second import added %v", again)
		}
	})
	t.Run("invalid and source", func(t *testing.T) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		scheduleFile(t, s, "1a-bad.md", "---\nunknown: true\n---\nBad")
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue/import", `{"source":""}`), http.StatusUnprocessableEntity, "invalid_prompt")
		if len(e.queue.Entries) != 0 {
			t.Fatalf("invalid import changed queue: %+v", e.queue.Entries)
		}
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue/import", `{"source":"other"}`), http.StatusConflict, "source_gone")
	})
}

func testQueueAPIErrors(t *testing.T) {
	t.Run("save and fault", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		save := writeQueue
		writeQueue = func(*settings, *queueState) error { return os.ErrPermission }
		response := queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("fail.md", "Fail", `"new_chain":true`))
		writeQueue = save
		queueWant(t, response, http.StatusInternalServerError, "internal_error")
		if len(e.queue.Entries) != 0 {
			t.Fatalf("failed save changed queue: %+v", e.queue.Entries)
		}
		e.mu.Lock()
		e.queueFault = os.ErrInvalid
		e.mu.Unlock()
		unavailable := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusServiceUnavailable, "queue_unavailable")
		if unavailable["retryable"] != true {
			t.Fatalf("queue_unavailable is not retryable: %v", unavailable)
		}
	})

	t.Run("delete splices", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		one, oneBody := queuePost(t, e, queueUpload("one.md", "One", `"new_chain":true`))
		oneID := queuePostedID(t, one, oneBody)
		two, twoBody := queuePost(t, e, queueUpload("two.md", "Two", `"after":["`+oneID+`"]`))
		twoID := queuePostedID(t, two, twoBody)
		three, threeBody := queuePost(t, e, queueUpload("three.md", "Three", `"after":["`+twoID+`"]`))
		threeID := queuePostedID(t, three, threeBody)
		body := queueWant(t, queueCall(t, e, http.MethodDelete, "/api/queue/"+twoID, `{}`), http.StatusOK, "")
		for _, value := range body["entries"].([]any) {
			entry := value.(map[string]any)
			if entry["id"] == threeID {
				after := entry["after"].([]any)
				if len(after) != 1 || after[0] != oneID {
					t.Fatalf("splice after = %v", after)
				}
			}
		}
	})
}

func testQueueAPIRawBytes(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	raw := []byte{0xff, 0x00, 'x'}
	scheduleFile(t, s, "binary.md", string(raw))
	response, body := queuePost(t, e, `{"file":"binary.md","new_chain":true}`)
	id := queuePostedID(t, response, body)
	detail := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue/"+id, ""), http.StatusOK, "")
	if detail["content"] != nil || detail["utf8"] != false {
		t.Fatalf("binary detail: %v", detail)
	}
	download := queueCall(t, e, http.MethodGet, "/api/queue/"+id+"/raw", "")
	if download.Code != http.StatusOK || !bytes.Equal(download.Body.Bytes(), raw) {
		t.Fatalf("binary download %d %v", download.Code, download.Body.Bytes())
	}
}

func testQueueAPIPutKeepsLinks(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	parent, parentBody := queuePost(t, e, queueUpload("parent.md", "Parent", `"new_chain":true`))
	parentID := queuePostedID(t, parent, parentBody)
	child, childBody := queuePost(t, e, queueUpload("child.md", "Child", `"after":["`+parentID+`"]`))
	childID := queuePostedID(t, child, childBody)
	tag := child.Header().Get("ETag")
	request := httptest.NewRequest(http.MethodPut, "/api/queue/"+childID, strings.NewReader(`{"content":"Changed"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("If-Match", tag)
	response := httptest.NewRecorder()
	e.handler().ServeHTTP(response, request)
	body := queueWant(t, response, http.StatusOK, "")
	after := body["after"].([]any)
	if len(after) != 1 || after[0] != parentID {
		t.Fatalf("PUT changed links: %v", body)
	}
}

func testQueueAPITimestamps(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	response, body := queuePost(t, e, queueUpload("time.md", "Time", `"new_chain":true`))
	queuePostedID(t, response, body)
	entry := body["entry"].(map[string]any)
	if _, err := time.Parse(time.RFC3339Nano, fmt.Sprint(entry["added"])); err != nil {
		t.Fatalf("added time %v: %v", entry["added"], err)
	}
}

func testQueueAPIStagedFolder(t *testing.T) {
	s := quietSettings(t, nil)
	outside := filepath.Join(t.TempDir(), "do-not-remove")
	write(t, outside, "kept")
	if removeQueueAPIPath(s, outside, "") {
		t.Fatal("an API cleanup accepted a path outside the queue")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside path was changed: %v", err)
	}
	staged, err := queueStage(s, []byte("staged"))
	must(t, err)
	if !removeQueueAPIPath(s, staged, "") {
		t.Fatal("a queue staging folder was not accepted")
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("staging folder stayed: %v", err)
	}
}
