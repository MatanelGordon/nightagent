package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pageFixture is an engine with one finished run on disk and a GET helper.
func pageFixture(t *testing.T, base string) (*engine, string, func(string) *httptest.ResponseRecorder) {
	t.Helper()
	s := testSettings(t, func(c config) { c["server"]["base_path"] = base })
	id := "2026-12-18_1700"
	r := run{ID: id, Started: time.Now(), Finished: time.Now()}
	for name, answer := range map[string]string{
		"1a-page.md": "Here it is.\n\n```html\n<!DOCTYPE html>\n<html><body><h1>Claude made this</h1><script>1</script></body></html>\n```\nDone.",
		"2a-text.md": "## Summary\n\nUse `<html>` with care.",
	} {
		r.Steps = append(r.Steps, &step{Name: name, Chain: "a", Slug: strings.TrimSuffix(name, ".md"), Status: "done", Report: "ready"})
		must(t, os.MkdirAll(filepath.Join(s.folder("results"), id, ".state"), 0750))
		write(t, filepath.Join(s.folder("results"), id, name), answer)
	}
	responses := filepath.Join(s.folder("responses"), id)
	must(t, os.MkdirAll(filepath.Join(responses, "folder.html"), 0750))
	write(t, filepath.Join(responses, "1a-page.html"), "<h1>Report one</h1>")
	write(t, filepath.Join(responses, ".hidden.html"), "hidden")
	secret := filepath.Join(filepath.Dir(s.file), "secret.html")
	write(t, secret, "secret")
	must(t, os.Symlink(secret, filepath.Join(responses, "link.html")))
	writer := &engine{s: s}
	must(t, writer.persist(&r))
	write(t, filepath.Join(responses, "index.html"), "<h1>Overview from an earlier release</h1>")
	e := engineFor(t, s)
	t.Cleanup(e.close)
	handler := e.handler()
	return e, id, func(path string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest("GET", base+path, nil))
		return response
	}
}

func TestResponsePages(t *testing.T) {
	for _, base := range []string{"", "/night"} {
		e, id, get := pageFixture(t, base)
		for _, path := range []string{"/responses/" + id + "/", "/responses/" + id + "/index.html", "/responses/" + id + "/1a-page.html"} {
			response := get(path)
			if response.Code != 200 || !strings.HasPrefix(response.Header().Get("Content-Type"), "text/html") {
				t.Fatalf("%s: %d %s", path, response.Code, response.Header().Get("Content-Type"))
			}
			if policy := response.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "frame-ancestors 'self'") {
				t.Fatalf("%s cannot open inside the app: %s", path, policy)
			}
		}
		for path, target := range map[string]string{
			"/responses":       base + "/#responses",
			"/responses/":      base + "/#responses",
			"/responses/" + id: base + "/responses/" + id + "/",
		} {
			response := get(path)
			if response.Code != http.StatusFound || response.Header().Get("Location") != target {
				t.Fatalf("%s: %d to %q, want %q", path, response.Code, response.Header().Get("Location"), target)
			}
		}
		for _, path := range []string{
			"/responses/missing/", "/responses/missing", "/responses/" + id + "/missing.html", "/responses/" + id + "/folder.html",
			"/responses/" + id + "/.hidden.html", "/responses/" + id + "/link.html", "/responses/../secret.html", "/responses/.." + "/",
			"/responses/" + id + "/1a-page.md", "/results/" + id + "/", "/results/" + id,
		} {
			if response := get(path); response.Code != 404 {
				t.Fatalf("%s returned %d to %q", path, response.Code, response.Header().Get("Location"))
			}
		}
		for _, path := range []string{"/responses/" + id + "/missing.html", "/results/" + id + "/missing.md", "/pages/" + id + "/other.html"} {
			response := get(path)
			if policy := response.Header().Get("Content-Security-Policy"); response.Code != 404 || !strings.Contains(policy, "frame-ancestors 'self'") || !strings.Contains(response.Body.String(), "does not exist") {
				t.Fatalf("%s leaves a blank frame in the viewer: %d %s %s", path, response.Code, policy, response.Body.String())
			}
		}
		report := filepath.Join(e.s.folder("responses"), id, "1a-page.html")
		before := get("/responses/" + id + "/1a-page.html")
		write(t, report, "<h1>Report two</h1>")
		later := time.Now().Add(time.Minute) // Both are the same size, and a fast disk gives them the same time.
		must(t, os.Chtimes(report, later, later))
		if after := get("/responses/" + id + "/1a-page.html"); after.Header().Get("Cache-Control") != "no-cache" || after.Header().Get("ETag") == before.Header().Get("ETag") {
			t.Fatalf("a regenerated report can stay hidden behind a cached copy: %v", after.Header())
		}
		index := get("/responses/" + id + "/").Body.String()
		for _, text := range []string{`href="1a-page.html"`, `href="../../results/` + id + `/2a-text.md"`} {
			if !strings.Contains(index, text) {
				t.Fatalf("night overview lacks %s:\n%s", text, index)
			}
		}
		if app := get("/"); !strings.Contains(app.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Fatal("the app itself must not open in a frame")
		}
	}
}

func TestClaudeHTMLPage(t *testing.T) {
	document := "<!doctype html>\n<html><body>Hi</body></html>"
	for name, test := range map[string]struct {
		answer, page string
	}{
		"whole answer":            {"\n" + document + "\n", document},
		"html tag first":          {"<html lang=\"en\"><body></body></html>", "<html lang=\"en\"><body></body></html>"},
		"upper case":              {"<!DOCTYPE HTML><HTML></HTML>", "<!DOCTYPE HTML><HTML></HTML>"},
		"fenced":                  {"Done:\n```html\n" + document + "\n```\nEnjoy.", document},
		"fenced, Windows lines":   {"Done:\r\n```html\r\n<html></html>\r\n```\r\n", "<html></html>"},
		"second block is a page":  {"```html\n<p>part</p>\n```\n```html\n" + document + "\n```", document},
		"fragment":                {"```html\n<p>part</p>\n```", ""},
		"talks about html":        {"I added `<html>` and <!doctype html> to the file.", ""},
		"another language":        {"```go\n// <html></html>\n```", ""},
		"unclosed fence":          {"```html\n" + document, ""},
		"empty":                   {"", ""},
		"tag that starts similar": {"<htmlish></htmlish>", ""},
	} {
		if page := htmlPage(test.answer); page != test.page {
			t.Errorf("%s: got %q, want %q", name, page, test.page)
		}
	}

	e, id, get := pageFixture(t, "")
	response := get("/pages/" + id + "/1a-page.html")
	if response.Code != 200 || !strings.HasPrefix(response.Header().Get("Content-Type"), "text/html") || !strings.HasPrefix(response.Body.String(), "<!DOCTYPE html>") || strings.Contains(response.Body.String(), "```") {
		t.Fatalf("page: %d %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Body.String(), `a.target="_blank"`) {
		t.Fatal("a link to another site would break the viewer")
	}
	if response.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("a rerun could show the old page: %v", response.Header())
	}
	policy := response.Header().Get("Content-Security-Policy")
	for _, rule := range []string{"sandbox allow-scripts", "default-src 'none'", "form-action 'none'", "frame-ancestors 'self'"} {
		if !strings.Contains(policy, rule) {
			t.Fatalf("policy lacks %s: %s", rule, policy)
		}
	}
	for _, rule := range []string{"allow-same-origin", "allow-top-navigation", "connect-src", "http"} {
		if strings.Contains(policy, rule) {
			t.Fatalf("policy must not contain %s: %s", rule, policy)
		}
	}
	for _, path := range []string{"/pages/" + id + "/2a-text.html", "/pages/" + id + "/1a-page.md", "/pages/" + id + "/", "/pages/", "/pages/../x.html"} {
		if code := get(path).Code; code != 404 {
			t.Fatalf("%s returned %d", path, code)
		}
	}
	// Runs from earlier releases have no page flag, so recovery sets it.
	e.mu.Lock()
	first, second := *e.getRun(id).getStep("1a-page.md"), *e.getRun(id).getStep("2a-text.md")
	e.mu.Unlock()
	if !first.Page || second.Page {
		t.Fatal("page flag is wrong after recovery")
	}
	for _, name := range []string{"1a-page.md", "2a-text.md"} {
		link := `href="../../pages/` + id + "/" + outputName(name, ".html")
		if got, want := strings.Contains(get("/responses/"+id+"/").Body.String(), link), name == "1a-page.md"; got != want {
			t.Fatalf("overview link %s present: %t", link, got)
		}
	}
	resetStep(&first, time.Now())
	if first.Page {
		t.Fatal("a requeued step still offers its old page")
	}
}

func TestStatusETag(t *testing.T) {
	e, _, _ := pageFixture(t, "")
	handler := e.handler()
	get := func(tag string) *httptest.ResponseRecorder {
		request := httptest.NewRequest("GET", "/api/status", nil)
		if tag != "" {
			request.Header.Set("If-None-Match", tag)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	first := get("")
	tag := first.Header().Get("ETag")
	if first.Code != 200 || tag == "" || first.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("status: %d %v", first.Code, first.Header())
	}
	if again := get(tag); again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Fatalf("unchanged status: %d, %d bytes", again.Code, again.Body.Len())
	}
	e.mu.Lock()
	e.runs[0].Paused = true
	e.mu.Unlock()
	if changed := get(tag); changed.Code != 200 || changed.Header().Get("ETag") == tag {
		t.Fatalf("changed status: %d", changed.Code)
	}
}

// stalledWriter blocks in Write, like a browser on a dead connection.
type stalledWriter struct {
	*httptest.ResponseRecorder
	writing, release chan struct{}
}

func (w stalledWriter) Write(b []byte) (int, error) {
	close(w.writing)
	<-w.release
	return w.ResponseRecorder.Write(b)
}

func TestSlowStatusClientDoesNotBlockRuns(t *testing.T) {
	e, _, _ := pageFixture(t, "")
	w := stalledWriter{httptest.NewRecorder(), make(chan struct{}), make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/status", nil))
	}()
	<-w.writing
	locked := make(chan struct{})
	go func() { e.mu.Lock(); e.mu.Unlock(); close(locked) }()
	select {
	case <-locked:
	case <-time.After(2 * time.Second):
		t.Error("a slow client holds the engine lock")
	}
	close(w.release)
	<-done
}

func TestLogTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "step.log")
	write(t, path, "first line\nsecond line\nthird\n")
	for tail, want := range map[string]int64{"": 0, "x": 0, "-5": 0, "0": 0, "1000": 0, "29": 0, "8": 23, "10": 23, "6": 29, "3": 29} {
		if got := tailOffset(path, tail); got != want {
			t.Errorf("tail %q starts at %d, want %d", tail, got, want)
		}
	}
	write(t, path, "one endless line")
	if got := tailOffset(path, "4"); got != 12 {
		t.Errorf("line without an end starts at %d", got)
	}
	if got := tailOffset(filepath.Join(t.TempDir(), "missing"), "4"); got != 0 {
		t.Errorf("missing log starts at %d", got)
	}
	text := "לילה טוב 🌙"
	for cut := 0; cut <= len(text); cut++ {
		head := wholeRunes([]byte(text[:cut]))
		if !strings.HasPrefix(text, string(head)) || strings.ContainsRune(strings.ToValidUTF8(string(head), "\uFFFD"), '\uFFFD') || cut-len(head) > 3 {
			t.Fatalf("cut at %d gives %q", cut, head)
		}
	}
	if got := wholeRunes([]byte{'a', 0x80, 0x80, 0x80, 0x80, 0x80}); len(got) != 6 {
		t.Errorf("invalid bytes are held back forever: %v", got)
	}
}

// api/logs belongs to the Activity page and is routed before api(), which holds the
// engine lock for a whole request. logsapi_test.go tests what it answers.
func TestLogsAPIRoute(t *testing.T) {
	for _, base := range []string{"", "/night"} {
		e, _, get := pageFixture(t, base)
		for path, status := range map[string]int{"/api/logs": 200, "/api/logs/": 200, "/api/logs/range": 400, "/api/logs/events/x": 404} {
			response := get(path)
			if response.Code != status || response.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s%s: %d %q %s", base, path, response.Code, response.Header().Get("Cache-Control"), response.Body.String())
			}
		}
		post := httptest.NewRequest("POST", base+"/api/logs/chat", strings.NewReader("{}"))
		post.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		e.handler().ServeHTTP(response, post)
		if response.Code != 400 || !strings.Contains(response.Body.String(), "kind must be") {
			t.Errorf("POST %s/api/logs/chat: %d %s", base, response.Code, response.Body.String())
		}
		if response := get("/api/logsx"); response.Code != 404 || strings.Contains(response.Body.String(), "log endpoint") {
			t.Errorf("%s/api/logsx went to the log: %s", base, response.Body.String())
		}
	}
}
