package main

import (
	"io/fs"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
)

// TestStaticFiles serves every file of web/ with its type, and nothing else.
func TestStaticFiles(t *testing.T) {
	types := map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".woff2": "font/woff2", ".html": "text/html; charset=utf-8"}
	for _, base := range []string{"", "/night"} {
		s := testSettings(t, func(c config) { c["server"]["base_path"] = base })
		e := engineFor(t, s)
		t.Cleanup(e.close)
		handler := e.handler()
		get := func(target string) *httptest.ResponseRecorder {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest("GET", target, nil))
			return response
		}
		files := 0
		must(t, fs.WalkDir(assets, "web", func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			files++
			want, err := assets.ReadFile(name)
			must(t, err)
			address := base + strings.TrimPrefix(name, "web")
			if name == "web/index.html" {
				address = base + "/"
			}
			response := get(address)
			if response.Code != 200 || response.Body.String() != string(want) {
				t.Fatalf("%s: %d, %d bytes", address, response.Code, response.Body.Len())
			}
			if got, want := response.Header().Get("Content-Type"), types[path.Ext(name)]; got != want {
				t.Errorf("%s has the type %q, want %q", address, got, want)
			}
			if response.Header().Get("Content-Security-Policy") != appPolicy {
				t.Errorf("%s has the policy %q", address, response.Header().Get("Content-Security-Policy"))
			}
			if base != "" && get(strings.TrimPrefix(address, base)).Code != 404 {
				t.Errorf("%s is served outside the base path", address)
			}
			return nil
		}))
		if files < 8 {
			t.Fatalf("only %d files in web/", files)
		}
		head := httptest.NewRecorder()
		handler.ServeHTTP(head, httptest.NewRequest("HEAD", base+"/app.js", nil))
		post := httptest.NewRequest("POST", base+"/app.js", strings.NewReader("{}"))
		post.Header.Set("Content-Type", "application/json")
		posted := httptest.NewRecorder()
		handler.ServeHTTP(posted, post)
		if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Type") != types[".js"] || posted.Code != 404 {
			t.Errorf("HEAD gave %d with %d bytes, POST %d", head.Code, head.Body.Len(), posted.Code)
		}
		for _, address := range []string{"/fonts", "/fonts/", "/index.html", "/../config.go", "/config.go", "/web/app.js", "/app.js/", "/fonts/../app.js", "/missing.js"} {
			if response := get(base + address); response.Code != 404 || strings.Contains(response.Body.String(), "woff2") {
				t.Errorf("%s: %d %.80q", base+address, response.Code, response.Body.String())
			}
		}
	}
}
