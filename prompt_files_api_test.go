package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var _ = registerEventLines("prompt.files_changed info file path? action bytes?")

func init() { newerThanNight["prompt.files_changed"] = true }

var _ = addEventCases(eventCase{event: "prompt.files_changed", cause: func(t *testing.T, got *capturedEvents) {
	s := quietSettings(t, nil)
	scheduleFile(t, s, "one.md", "One")
	e := idleEngine(t, s)
	if response := filesRequest(e, http.MethodPut, "/api/prompts/one.md/files/data.txt", strings.NewReader("data")); response.Code != http.StatusOK {
		t.Fatalf("upload answered %d: %s", response.Code, response.Body)
	}
	if response := filesRequest(e, http.MethodDelete, "/api/prompts/one.md/files/data.txt", nil); response.Code != http.StatusOK {
		t.Fatalf("delete answered %d: %s", response.Code, response.Body)
	}
	found := got.named("prompt.files_changed")
	if len(found) != 2 || !is(found[0], "file", "one.md") || !is(found[0], "path", "data.txt") || !is(found[0], "action", "saved") || !is(found[0], "bytes", 4) ||
		!is(found[1], "file", "one.md") || !is(found[1], "path", "data.txt") || !is(found[1], "action", "deleted") || !lacks(found[1], "bytes") {
		t.Fatalf("files changed events: %+v", found)
	}
}})

func filesRequest(e *engine, method, target string, body io.Reader) *httptest.ResponseRecorder {
	if body == nil {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, body)
	if method == http.MethodPut && strings.Contains(target, "/api/prompts/") && strings.Contains(target, "/files/") {
		req.Header.Set("Content-Type", "application/octet-stream")
	} else if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	e.handler().ServeHTTP(response, req)
	return response
}

func filesAnswer(t *testing.T, response *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	answer := queueJSON(t, response)
	if response.Code != status || code != "" && answer["code"] != code {
		t.Fatalf("answered %d %v, want %d %s: %s", response.Code, answer["code"], status, code, response.Body)
	}
	return answer
}

func filesPrompt(t *testing.T, s *settings, name string, files map[string][]byte) string {
	t.Helper()
	scheduleFile(t, s, name, "Use the files")
	root := filepath.Join(s.folder("inbox"), filesFolder(name))
	writeFilesTree(t, root, files)
	return root
}

func fileItemValues(t *testing.T, answer map[string]any) map[string]int64 {
	t.Helper()
	items, ok := answer["items"].([]any)
	if !ok {
		t.Fatalf("file list has no items: %v", answer)
	}
	result := map[string]int64{}
	for _, value := range items {
		item, _ := value.(map[string]any)
		result[fmt.Sprint(item["path"])] = int64(item["bytes"].(float64))
	}
	return result
}

func TestPromptFilesAPI(t *testing.T) {
	t.Run("prompt list", testPromptFilesAPIList)
	t.Run("download", testPromptFilesAPIDownload)
	t.Run("upload and delete", testPromptFilesAPIWrite)
	t.Run("queue", testPromptFilesAPIQueue)
	t.Run("history", testPromptFilesAPIHistory)
	t.Run("paths", testPromptFilesAPIPaths)
	t.Run("swapped parent", testPromptFilesAPISwappedParent)
	t.Run("limits", testPromptFilesAPILimits)
	t.Run("durable upload", testPromptFilesAPIDurable)
	t.Run("missing prompt", testPromptFilesAPIMissingPrompt)
	t.Run("concurrent uploads", testPromptFilesAPIConcurrentUploads)
	t.Run("request guards", testPromptFilesAPIRequestGuards)
}

func testPromptFilesAPIList(t *testing.T) {
	s := quietSettings(t, nil)
	filesPrompt(t, s, "one.md", map[string][]byte{"a.txt": []byte("a"), "nested/b.bin": {0, 1, 2}})
	e := idleEngine(t, s)
	answer := filesAnswer(t, filesRequest(e, http.MethodGet, "/api/prompts/one.md/files", nil), http.StatusOK, "")
	items := fileItemValues(t, answer)
	if answer["count"] != float64(2) || answer["bytes"] != float64(4) || answer["issue"] != nil || items["a.txt"] != 1 || items["nested/b.bin"] != 3 {
		t.Fatalf("list: %v", answer)
	}
	response := filesRequest(e, http.MethodGet, "/api/prompts", nil)
	var prompts []map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &prompts); response.Code != http.StatusOK || err != nil || len(prompts) != 1 || prompts[0]["has_files"] != true {
		t.Fatalf("prompt list has no files marker: %d %v, %v", response.Code, prompts, err)
	}
}

func testPromptFilesAPIDownload(t *testing.T) {
	s := quietSettings(t, nil)
	filesPrompt(t, s, "one.md", map[string][]byte{"page.html": []byte("<script>bad()</script>")})
	e := idleEngine(t, s)
	response := filesRequest(e, http.MethodGet, "/api/prompts/one.md/files/page.html", nil)
	if response.Code != http.StatusOK || response.Body.String() != "<script>bad()</script>" || response.Header().Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(response.Header().Get("Content-Disposition"), "attachment") || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download: %d %v %q", response.Code, response.Header(), response.Body.String())
	}
	filesAnswer(t, filesRequest(e, http.MethodGet, "/api/prompts/one.md/files/missing.txt", nil), http.StatusNotFound, "not_found")
}

func testPromptFilesAPIWrite(t *testing.T) {
	s := quietSettings(t, nil)
	scheduleFile(t, s, "one.md", "One")
	e := idleEngine(t, s)
	for _, content := range []string{"first", "replacement"} {
		filesAnswer(t, filesRequest(e, http.MethodPut, "/api/prompts/one.md/files/nested/data.txt", strings.NewReader(content)), http.StatusOK, "")
		got, err := os.ReadFile(filepath.Join(s.folder("inbox"), "one.files", "nested", "data.txt"))
		if err != nil || string(got) != content {
			t.Fatalf("saved file is %q: %v", got, err)
		}
	}
	filesPrompt(t, s, "other.md", map[string][]byte{"keep.txt": []byte("keep")})
	filesAnswer(t, filesRequest(e, http.MethodDelete, "/api/prompts/one.md/files/nested/data.txt", nil), http.StatusOK, "")
	if _, err := os.Stat(filepath.Join(s.folder("inbox"), "one.files", "nested", "data.txt")); !os.IsNotExist(err) {
		t.Fatalf("deleted file stayed: %v", err)
	}
	filesAnswer(t, filesRequest(e, http.MethodDelete, "/api/prompts/other.md/files", nil), http.StatusOK, "")
	if _, err := os.Stat(filepath.Join(s.folder("inbox"), "other.files")); !os.IsNotExist(err) {
		t.Fatalf("deleted folder stayed: %v", err)
	}
}

func testPromptFilesAPIQueue(t *testing.T) {
	s := quietSettings(t, nil)
	filesPrompt(t, s, "waiting.md", map[string][]byte{"data.csv": []byte("a,b\n1,2\n")})
	e := idleEngine(t, s)
	response, body := queuePost(t, e, `{"file":"waiting.md","new_chain":true}`)
	id := queuePostedID(t, response, body)
	list := filesAnswer(t, filesRequest(e, http.MethodGet, "/api/queue/"+id+"/files", nil), http.StatusOK, "")
	if list["count"] != float64(1) || fileItemValues(t, list)["data.csv"] != 8 {
		t.Fatalf("queue files: %v", list)
	}
	download := filesRequest(e, http.MethodGet, "/api/queue/"+id+"/files/data.csv", nil)
	if download.Code != http.StatusOK || download.Body.String() != "a,b\n1,2\n" {
		t.Fatalf("queue download: %d %q", download.Code, download.Body.String())
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		filesAnswer(t, filesRequest(e, method, "/api/queue/"+id+"/files/data.csv", strings.NewReader("change")), http.StatusMethodNotAllowed, "method_not_allowed")
	}
	filesAnswer(t, filesRequest(e, http.MethodGet, "/api/queue/ffffffffffffffff/files", nil), http.StatusNotFound, "not_found")
}

func historyFilesRun(t *testing.T, e *engine, s *settings, name string, files map[string][]byte) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "files")
	writeFilesTree(t, root, files)
	manifest, err := filesManifestAt(root, limitsOf(s))
	must(t, err)
	p := historyInboxPrompt(s, name, "Past prompt")
	p.Files, p.FilesDir = manifest, root
	return finishedHistoryRun(t, e, time.Now().Add(-time.Hour), "manual", p)
}

func testPromptFilesAPIHistory(t *testing.T) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	runID := historyFilesRun(t, e, s, "1a-past.md", map[string][]byte{"past.txt": []byte("past")})
	list := filesAnswer(t, filesRequest(e, http.MethodGet, "/api/history/"+runID+"/1a-past.md/files", nil), http.StatusOK, "")
	if list["count"] != float64(1) || fileItemValues(t, list)["past.txt"] != 4 {
		t.Fatalf("history files: %v", list)
	}
	download := filesRequest(e, http.MethodGet, "/api/history/"+runID+"/1a-past.md/files/past.txt", nil)
	if download.Code != http.StatusOK || download.Body.String() != "past" {
		t.Fatalf("history download: %d %q", download.Code, download.Body.String())
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		filesAnswer(t, filesRequest(e, method, "/api/history/"+runID+"/1a-past.md/files/past.txt", strings.NewReader("change")), http.StatusMethodNotAllowed, "method_not_allowed")
	}
	locked(e, runID, func(r *run) { r.Archive = &outputState{State: "removed", At: time.Now().UTC(), KeepDays: 7} })
	filesAnswer(t, filesRequest(e, http.MethodGet, "/api/history/"+runID+"/1a-past.md/files", nil), http.StatusGone, "prompt_removed")
}

func testPromptFilesAPIPaths(t *testing.T) {
	s := quietSettings(t, nil)
	root := filesPrompt(t, s, "one.md", map[string][]byte{"safe.txt": []byte("safe")})
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret"), "secret")
	must(t, os.Symlink(outside, filepath.Join(root, "lnk")))
	e := idleEngine(t, s)
	bad := []string{"../secret", "%2e%2e/secret", "bad%00name", "dir%5cname", "/absolute", "lnk/secret"}
	for _, rel := range bad {
		t.Run(strings.ReplaceAll(rel, "/", "_"), func(t *testing.T) {
			filesAnswer(t, filesRequest(e, http.MethodGet, "/api/prompts/one.md/files/"+rel, nil), http.StatusBadRequest, "invalid_path")
		})
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		filesAnswer(t, filesRequest(e, method, "/api/prompts/one.md/files/%2e%2e/secret", strings.NewReader("changed")), http.StatusBadRequest, "invalid_path")
		filesAnswer(t, filesRequest(e, method, "/api/prompts/one.md/files/lnk/secret", strings.NewReader("changed")), http.StatusBadRequest, "invalid_path")
	}
	if got, err := os.ReadFile(filepath.Join(outside, "secret")); err != nil || string(got) != "secret" {
		t.Fatalf("delete through link changed outside file to %q: %v", got, err)
	}
	must(t, os.Remove(filepath.Join(root, "lnk")))
	filesAnswer(t, filesRequest(e, http.MethodPut, "/api/prompts/one.md/files/%252e%252e/kept.txt", strings.NewReader("inside")), http.StatusOK, "")
	if got, err := os.ReadFile(filepath.Join(root, "%2e%2e", "kept.txt")); err != nil || string(got) != "inside" {
		t.Fatalf("path was decoded more than once: %q, %v", got, err)
	}

	must(t, os.RemoveAll(root))
	must(t, os.Symlink(outside, root))
	for _, test := range []struct{ method, tail string }{{http.MethodGet, ""}, {http.MethodPut, "/new.txt"}, {http.MethodDelete, ""}} {
		filesAnswer(t, filesRequest(e, test.method, "/api/prompts/one.md/files"+test.tail, strings.NewReader("new")), http.StatusBadRequest, "invalid_path")
	}
	if got, err := os.ReadFile(filepath.Join(outside, "secret")); err != nil || string(got) != "secret" {
		t.Fatalf("root link changed outside file to %q: %v", got, err)
	}
}

// swapFilesParent renames nested to checked and links nested to outside the
// first time a route has opened the folder of its file.
func swapFilesParent(t *testing.T, root, outside string) {
	original := filesRouteResolved
	t.Cleanup(func() { filesRouteResolved = original })
	filesRouteResolved = func() {
		filesRouteResolved = func() {}
		must(t, os.Rename(filepath.Join(root, "nested"), filepath.Join(root, "checked")))
		must(t, os.Symlink(outside, filepath.Join(root, "nested")))
	}
}

func testPromptFilesAPISwappedParent(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			s := quietSettings(t, nil)
			root := filesPrompt(t, s, "one.md", map[string][]byte{"nested/data.txt": []byte("inside")})
			outside := t.TempDir()
			write(t, filepath.Join(outside, "data.txt"), "outside")
			swapFilesParent(t, root, outside)
			response := filesRequest(idleEngine(t, s), method, "/api/prompts/one.md/files/nested/data.txt", strings.NewReader("new"))
			if got, err := os.ReadFile(filepath.Join(outside, "data.txt")); err != nil || string(got) != "outside" {
				t.Fatalf("%s through a replaced parent changed the outside file to %q: %v (answered %d)", method, got, err, response.Code)
			}
			checked, err := os.ReadFile(filepath.Join(root, "checked", "data.txt"))
			switch method {
			case http.MethodGet:
				if response.Code != http.StatusOK || response.Body.String() != "inside" {
					t.Fatalf("download followed a replacement parent: %d %q", response.Code, response.Body.String())
				}
			case http.MethodPut:
				if response.Code == http.StatusOK && string(checked) != "new" || response.Code != http.StatusOK && response.Code != http.StatusBadRequest {
					t.Fatalf("upload answered %d and left %q: %v", response.Code, checked, err)
				}
			case http.MethodDelete:
				if response.Code != http.StatusOK || !os.IsNotExist(err) {
					t.Fatalf("delete answered %d and left %q: %v", response.Code, checked, err)
				}
			}
		})
	}
	t.Run("walk", func(t *testing.T) {
		s := quietSettings(t, nil)
		root := filesPrompt(t, s, "one.md", map[string][]byte{"a/b/data.txt": []byte("inside")})
		outside := t.TempDir()
		writeFilesTree(t, outside, map[string][]byte{"b/secret.txt": []byte("outside")})
		original := filesWalkOpened
		t.Cleanup(func() { filesWalkOpened = original })
		filesWalkOpened = func(rel string) {
			if rel == "a" {
				filesWalkOpened = original
				must(t, os.Rename(filepath.Join(root, "a"), filepath.Join(root, "moved")))
				must(t, os.Symlink(outside, filepath.Join(root, "a")))
			}
		}
		answer := filesAnswer(t, filesRequest(idleEngine(t, s), http.MethodGet, "/api/prompts/one.md/files", nil), http.StatusOK, "")
		if items := fileItemValues(t, answer); answer["issue"] != nil || len(items) != 1 || items["a/b/data.txt"] != 6 {
			t.Fatalf("a walk followed a replacement folder: %v", answer)
		}
	})
}

func testPromptFilesAPILimits(t *testing.T) {
	s := quietSettings(t, func(c config) {
		c["files"]["max_mb"] = 1
		c["files"]["max_count"] = 1
	})
	scheduleFile(t, s, "one.md", "One")
	e := idleEngine(t, s)
	filesAnswer(t, filesRequest(e, http.MethodPut, "/api/prompts/one.md/files/large.bin", bytes.NewReader(make([]byte, (1<<20)+1))), http.StatusRequestEntityTooLarge, "too_large")
	filesAnswer(t, filesRequest(e, http.MethodPut, "/api/prompts/one.md/files/one.txt", strings.NewReader("one")), http.StatusOK, "")
	answer := filesAnswer(t, filesRequest(e, http.MethodPut, "/api/prompts/one.md/files/two.txt", strings.NewReader("two")), http.StatusUnprocessableEntity, "invalid_files")
	fields, _ := answer["fields"].(map[string]any)
	if !strings.Contains(fmt.Sprint(fields["files"]), "more than 1 files") {
		t.Fatalf("count refusal: %v", answer)
	}
	if _, err := os.Stat(filepath.Join(s.folder("inbox"), "one.files", "two.txt")); !os.IsNotExist(err) {
		t.Fatalf("refused upload was committed: %v", err)
	}
}

// An upload answers 200 only after the folder of the file and every folder it
// made are synced, and a folder that cannot be synced fails it.
func testPromptFilesAPIDurable(t *testing.T) {
	s := quietSettings(t, nil)
	scheduleFile(t, s, "one.md", "One")
	e := idleEngine(t, s)
	var synced []string
	failing := false
	original := syncFilesFolder
	t.Cleanup(func() { syncFilesFolder = original })
	syncFilesFolder = func(dir *filesDir) error {
		synced = append(synced, filepath.Clean(dir.Name()))
		if failing {
			return errors.New("injected sync failure")
		}
		return original(dir)
	}
	filesAnswer(t, filesRequest(e, http.MethodPut, "/api/prompts/one.md/files/nested/deeper/data.txt", strings.NewReader("first")), http.StatusOK, "")
	inbox := filepath.Clean(s.folder("inbox"))
	for _, want := range []string{inbox, filepath.Join(inbox, "one.files"), filepath.Join(inbox, "one.files", "nested"), filepath.Join(inbox, "one.files", "nested", "deeper")} {
		if !slices.Contains(synced, want) {
			t.Fatalf("upload did not sync %s: %q", want, synced)
		}
	}
	synced, failing = nil, true
	response := filesRequest(e, http.MethodPut, "/api/prompts/one.md/files/nested/deeper/data.txt", strings.NewReader("second"))
	if response.Code != http.StatusInternalServerError || !slices.Contains(synced, filepath.Join(inbox, "one.files", "nested", "deeper")) {
		t.Fatalf("an upload whose folder was not synced answered %d after syncing %q: %s", response.Code, synced, response.Body)
	}
}

func testPromptFilesAPIMissingPrompt(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	for _, test := range []struct{ method, tail string }{
		{http.MethodGet, ""}, {http.MethodGet, "/data.txt"}, {http.MethodPut, "/data.txt"}, {http.MethodDelete, ""},
	} {
		filesAnswer(t, filesRequest(e, test.method, "/api/prompts/missing.md/files"+test.tail, strings.NewReader("data")), http.StatusNotFound, "not_found")
	}
}

type gatedUpload struct {
	once    sync.Once
	reader  *strings.Reader
	started chan<- struct{}
	release <-chan struct{}
}

func (r *gatedUpload) Read(p []byte) (int, error) {
	r.once.Do(func() {
		r.started <- struct{}{}
		<-r.release
	})
	return r.reader.Read(p)
}

func testPromptFilesAPIConcurrentUploads(t *testing.T) {
	s := quietSettings(t, nil)
	scheduleFile(t, s, "one.md", "One")
	e := idleEngine(t, s)
	started, release := make(chan struct{}, 2), make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	for i, body := range []string{"first", "second"} {
		i, body := i, body
		go func() {
			reader := &gatedUpload{reader: strings.NewReader(body), started: started, release: release}
			responses <- filesRequest(e, http.MethodPut, fmt.Sprintf("/api/prompts/one.md/files/%d.txt", i), reader)
		}()
	}
	deadline := time.After(2 * time.Second)
	for n := 0; n < 2; n++ {
		select {
		case <-started:
		case <-deadline:
			close(release)
			t.Fatal("both upload bodies were not read concurrently outside the engine lock")
		}
	}
	close(release)
	for n := 0; n < 2; n++ {
		filesAnswer(t, <-responses, http.StatusOK, "")
	}
	for name, want := range map[string]string{"0.txt": "first", "1.txt": "second"} {
		got, err := os.ReadFile(filepath.Join(s.folder("inbox"), "one.files", name))
		if err != nil || string(got) != want {
			t.Fatalf("%s is %q: %v", name, got, err)
		}
	}
}

func testPromptFilesAPIRequestGuards(t *testing.T) {
	s := quietSettings(t, nil)
	scheduleFile(t, s, "one.md", "One")
	e := idleEngine(t, s)
	for _, typ := range []string{"application/json", "multipart/form-data", "text/plain", "application/octet-stream-other"} {
		response := send(e, http.MethodPut, "/api/prompts/one.md/files/item", "bytes", func(req *http.Request) { req.Header.Set("Content-Type", typ) })
		if response.Code != http.StatusUnsupportedMediaType {
			t.Errorf("PUT with %q returned %d", typ, response.Code)
		}
	}
	response := send(e, http.MethodPut, "/api/prompts/one.md/files/item", "bytes", func(req *http.Request) {
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
	})
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross-site upload answered %d", response.Code)
	}
	wrongMethod := filesRequest(e, http.MethodPost, "/api/prompts/one.md/files", strings.NewReader(`{}`))
	filesAnswer(t, wrongMethod, http.StatusMethodNotAllowed, "method_not_allowed")
	if allow := strings.Join(wrongMethod.Header().Values("Allow"), ","); !strings.Contains(allow, http.MethodGet) || !strings.Contains(allow, http.MethodDelete) {
		t.Fatalf("wrong method Allow = %q", allow)
	}
}
