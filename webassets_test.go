package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"net/http/httptest"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
)

// TestStaticFiles serves every file of web/ with its type, and nothing else.
func TestStaticFiles(t *testing.T) {
	types := map[string]string{".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".woff2": "font/woff2", ".html": "text/html; charset=utf-8", ".wasm": "application/wasm", ".svg": "image/svg+xml"}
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
			address := base + strings.TrimPrefix(name, "web")
			if name == "web/index.html" {
				address = base + "/"
			}
			if name == "web/vendor/SHA256SUMS" { // for the checksums only, not a file of the page
				if response := get(address); response.Code != 404 {
					t.Errorf("%s: %d", address, response.Code)
				}
				return nil
			}
			files++
			want, err := assets.ReadFile(name)
			must(t, err)
			response := get(address)
			if response.Code != 200 || response.Body.String() != string(want) {
				t.Fatalf("%s: %d, %d bytes", address, response.Code, response.Body.Len())
			}
			if got, want := response.Header().Get("Content-Type"), types[path.Ext(name)]; got != want {
				t.Errorf("%s has the type %q, want %q", address, got, want)
			}
			policy := appPolicy
			if name == "web/logs-worker.js" {
				policy = workerPolicy
			}
			if response.Header().Get("Content-Security-Policy") != policy {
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
		for _, address := range []string{"/fonts", "/fonts/", "/index.html", "/../config.go", "/config.go", "/web/app.js", "/app.js/", "/fonts/../app.js", "/missing.js",
			"/vendor", "/vendor/", "/vendor/monaco-0.58.0/vs", "/vendor/monaco-0.58.0/vs/", "/vendor/sqljs-1.17.0/../SHA256SUMS", "/vendor/missing.wasm"} {
			if response := get(base + address); response.Code != 404 || strings.Contains(response.Body.String(), "woff2") || strings.Contains(response.Body.String(), "sql-wasm") {
				t.Errorf("%s: %d %.80q", base+address, response.Code, response.Body.String())
			}
		}
	}
}

// vendored are the files of plan.md, unchanged from sql.js 1.17.0 and monaco-editor 0.58.0.
var vendored = map[string]string{
	"sqljs-1.17.0/sql-wasm.js":                          "d6a9cc234ef1104c49d5c3756bc5c85e312213e9d072fdcdb4523089a51d0fcd",
	"sqljs-1.17.0/sql-wasm.wasm":                        "6918fd54c1192011b85af0365a819411285bb5579b9ae6a7308778a1750a2765",
	"monaco-0.58.0/vs/loader.js":                        "35b59df80b41a8b73bf1ceb159b44f040567c2ab53f4e77a3d002d9dc39d55d1",
	"monaco-0.58.0/vs/editor.js":                        "019232b4930e6434e03ca43dbc1f0d0f92ded55b9b53c25e60109772f176af49",
	"monaco-0.58.0/vs/editor-CG9c2pE-.js":               "bc34aecdb29d5f51297784776a071dc9627c63b91f9e421d0c50d601f038227a",
	"monaco-0.58.0/vs/toggleHighContrast-CmI6H2gJ.js":   "08fd9c9e3ae64576dad42660a76563cbe34f4981690883048e5ca8f2ecc3e17b",
	"monaco-0.58.0/vs/editor/editor.main.css":           "16c2e264aab4c80edefa5cd7c51c9ef3fbac1c5bb7df5e152cad0d745516084d",
	"monaco-0.58.0/vs/assets/editor.worker-Dpo8bqBT.js": "b9b9b312faf356e4da70df94fa1a79c7657bc1dcfa9934dcc50e1b38decaa4b9",
}

// TestVendored keeps SQLite and Monaco as the plan fixed them: the same eight
// files, byte for byte, built into the program, with their licences.
func TestVendored(t *testing.T) {
	sums, err := assets.ReadFile("web/vendor/SHA256SUMS")
	must(t, err)
	listed := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(sums), "\n"), "\n") {
		sum, name, ok := strings.Cut(line, "  ")
		if !ok || listed[name] != "" {
			t.Fatalf("SHA256SUMS has the line %q", line)
		}
		listed[name] = sum
	}
	if !reflect.DeepEqual(listed, vendored) {
		t.Errorf("SHA256SUMS lists %v, want %v", listed, vendored)
	}
	found := map[string]bool{}
	must(t, fs.WalkDir(assets, "web/vendor", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || name == "web/vendor/SHA256SUMS" {
			return err
		}
		found[strings.TrimPrefix(name, "web/vendor/")] = true
		return nil
	}))
	for name, want := range vendored {
		b, err := assets.ReadFile("web/vendor/" + name)
		if err != nil {
			t.Errorf("%s is not embedded: %v", name, err)
			continue
		}
		disk, err := os.ReadFile("web/vendor/" + name)
		must(t, err)
		if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != want || string(disk) != string(b) {
			t.Errorf("%s has the checksum %x, want %s", name, sum, want)
		}
		delete(found, name)
	}
	if len(found) > 0 {
		t.Errorf("web/vendor has files that the plan does not name: %v", found)
	}
	for file, words := range map[string][]string{
		"LICENSES/sqljs.txt":              {"MIT license", "sql.js authors"},
		"LICENSES/monaco.txt":             {"The MIT License (MIT)", "Microsoft Corporation"},
		"LICENSES/monaco-third-party.txt": {"THIRD-PARTY SOFTWARE NOTICES AND INFORMATION"},
	} {
		b, err := os.ReadFile(file)
		must(t, err)
		for _, word := range words {
			if !strings.Contains(string(b), word) {
				t.Errorf("%s does not say %q", file, word)
			}
		}
	}
}

// TestPolicy gives only the SQLite worker the right to compile WebAssembly,
// keeps the vendored files for a year, and the answers of the log never.
func TestPolicy(t *testing.T) {
	if strings.Contains(appPolicy, "wasm") || !strings.Contains(appPolicy, "script-src 'self';") {
		t.Fatalf("the page may compile WebAssembly: %s", appPolicy)
	}
	if want := strings.Replace(appPolicy, "script-src 'self';", "script-src 'self' 'wasm-unsafe-eval';", 1); workerPolicy != want {
		t.Fatalf("the worker has the policy %q", workerPolicy)
	}
	if vendorCache != "public, max-age=31536000, immutable" {
		t.Errorf("the vendored files are kept with %q", vendorCache)
	}
	for _, base := range []string{"", "/night"} {
		s := testSettings(t, func(c config) { c["server"]["base_path"] = base })
		e := engineFor(t, s)
		t.Cleanup(e.close)
		handler := e.handler()
		get := func(target string) *httptest.ResponseRecorder {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest("GET", base+target, nil))
			return response
		}
		for _, c := range []struct{ address, policy, cache, kind string }{
			{"/", appPolicy, "", "text/html; charset=utf-8"},
			{"/app.js", appPolicy, "", "text/javascript; charset=utf-8"},
			{"/logs-worker.js", workerPolicy, "", "text/javascript; charset=utf-8"},
			{"/vendor/sqljs-1.17.0/sql-wasm.js", appPolicy, vendorCache, "text/javascript; charset=utf-8"},
			{"/vendor/sqljs-1.17.0/sql-wasm.wasm", appPolicy, vendorCache, "application/wasm"},
			{"/vendor/monaco-0.58.0/vs/loader.js", appPolicy, vendorCache, "text/javascript; charset=utf-8"},
			{"/vendor/monaco-0.58.0/vs/assets/editor.worker-Dpo8bqBT.js", appPolicy, vendorCache, "text/javascript; charset=utf-8"},
			{"/vendor/monaco-0.58.0/vs/editor/editor.main.css", appPolicy, vendorCache, "text/css; charset=utf-8"},
		} {
			response := get(c.address)
			header := response.Header()
			if response.Code != 200 || header.Get("Content-Security-Policy") != c.policy || header.Get("Cache-Control") != c.cache || header.Get("Content-Type") != c.kind {
				t.Errorf("%s: %d, policy %q, cache %q, type %q", base+c.address, response.Code, header.Get("Content-Security-Policy"), header.Get("Cache-Control"), header.Get("Content-Type"))
			}
			if header.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("%s may be sniffed", base+c.address)
			}
		}
		for _, address := range []string{"/api/logs", "/api/logs/events", "/api/logs/size", "/api/logs/nothing"} {
			if response := get(address); response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Content-Security-Policy") != appPolicy {
				t.Errorf("%s: %d, cache %q", base+address, response.Code, response.Header().Get("Cache-Control"))
			}
		}
	}
}
