package main

import (
	"io/fs"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
)

// TestStaticFiles serves every production UI file with its type and cache
// policy, under the configured base path and nowhere else.
func TestStaticFiles(t *testing.T) {
	types := map[string]string{
		".css": "text/css; charset=utf-8", ".html": "text/html; charset=utf-8",
		".js": "text/javascript; charset=utf-8", ".svg": "image/svg+xml",
		".wasm": "application/wasm", ".woff2": "font/woff2", ".webp": "image/webp",
	}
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
		must(t, fs.WalkDir(assets, "web/dist", func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			files++
			rel := strings.TrimPrefix(name, "web/dist/")
			address := base + "/" + rel
			if rel == "index.html" {
				address = base + "/"
			}
			want, err := assets.ReadFile(name)
			must(t, err)
			response := get(address)
			if response.Code != 200 || response.Body.String() != string(want) {
				t.Fatalf("%s: %d, %d bytes", address, response.Code, response.Body.Len())
			}
			if got, want := response.Header().Get("Content-Type"), types[path.Ext(name)]; got != want {
				t.Errorf("%s has the type %q, want %q", address, got, want)
			}
			cache := ""
			if rel == "index.html" {
				cache = "no-cache"
			} else if hashedAsset.MatchString(rel) {
				cache = immutableCache
			}
			if got := response.Header().Get("Cache-Control"); got != cache {
				t.Errorf("%s has the cache policy %q, want %q", address, got, cache)
			}
			policy := appPolicy
			if asset, ok := assetFor(rel); ok && asset.Policy != "" {
				policy = asset.Policy
			}
			if got := response.Header().Get("Content-Security-Policy"); got != policy {
				t.Errorf("%s has the policy %q, want %q", address, got, policy)
			}
			if response.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("%s may be sniffed", address)
			}
			if base != "" && get(strings.TrimPrefix(address, base)).Code != 404 {
				t.Errorf("%s is served outside the base path", address)
			}
			return nil
		}))
		if files < 6 {
			t.Fatalf("only %d files in web/dist", files)
		}

		head := httptest.NewRecorder()
		handler.ServeHTTP(head, httptest.NewRequest("HEAD", base+"/", nil))
		post := httptest.NewRequest("POST", base+"/", strings.NewReader("{}"))
		post.Header.Set("Content-Type", "application/json")
		posted := httptest.NewRecorder()
		handler.ServeHTTP(posted, post)
		if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Cache-Control") != "no-cache" || posted.Code != 404 {
			t.Errorf("HEAD gave %d with %d bytes, POST %d", head.Code, head.Body.Len(), posted.Code)
		}
		for _, address := range []string{
			"/assets", "/assets/", "/index.html", "/../config.go", "/config.go", "/web/index.html",
			"/assets/../index.html", "/missing.js", "/src/main.ts", "/missing.css",
		} {
			if response := get(base + address); response.Code != 404 {
				t.Errorf("%s: %d", base+address, response.Code)
			}
		}
	}
}

// TestWebpAsset serves Moon mode's textures: a .webp has its type, a hashed one
// the immutable cache, and none gets a policy of its own.
func TestWebpAsset(t *testing.T) {
	for _, test := range []struct {
		name, cache string
	}{
		{"assets/moon-color-Bq3x9ZkA.webp", immutableCache},
		{"assets/textures/moon-height-Bq3x9ZkA.webp", immutableCache},
		{"moon.webp", ""},
	} {
		asset, ok := assetFor(test.name)
		if !ok || asset.Type != "image/webp" || asset.Cache != test.cache || asset.Policy != "" {
			t.Errorf("%s: ok %t, type %q, cache %q, policy %q", test.name, ok, asset.Type, asset.Cache, asset.Policy)
		}
	}
}

// TestPolicy keeps WebAssembly compilation on the future SQLite worker alone.
// Hashed build assets are immutable; the shell and stable worker name are not.
func TestPolicy(t *testing.T) {
	if strings.Contains(appPolicy, "wasm") || !strings.Contains(appPolicy, "script-src 'self';") {
		t.Fatalf("the page may compile WebAssembly: %s", appPolicy)
	}
	wantWorker := strings.Replace(appPolicy, "script-src 'self';", "script-src 'self' 'wasm-unsafe-eval';", 1)
	if workerPolicy != wantWorker {
		t.Fatalf("the worker has the policy %q", workerPolicy)
	}
	for _, test := range []struct {
		name, cache, policy string
	}{
		{"index.html", "no-cache", ""},
		{"assets/index-CksETa1V.js", immutableCache, ""},
		{"assets/inter-CWi-zmRD.woff2", immutableCache, ""},
		{"assets/logs-worker.js", "", workerPolicy},
		{"favicon.svg", "", ""},
	} {
		asset, ok := assetFor(test.name)
		if !ok || asset.Cache != test.cache || asset.Policy != test.policy {
			t.Errorf("%s: ok %t, cache %q, policy %q", test.name, ok, asset.Cache, asset.Policy)
		}
	}
	for _, name := range []string{"assets/logs-worker-HASH.js", "logs-worker.js", "assets/logs-worker.css"} {
		asset, ok := assetFor(name)
		if !ok || asset.Policy != "" {
			t.Errorf("%s received the worker policy", name)
		}
	}
}
