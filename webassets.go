package main

import (
	"embed"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

// The files of the page, built into the program. Which of them are served, with
// which type, cache and policy, is decided here, so a new file needs no change
// to the routes.

// The app is served only from Vite's production directory. The favicon stays
// separately embedded for the unauthenticated icon route, and Inter because
// generated reports include it as a data URL.
//
//go:embed web/dist web/favicon.svg web/fonts/inter.woff2
var assets embed.FS

// webAsset says how a file of web/ is served. An empty Cache sends no
// Cache-Control, and an empty Policy keeps the app's own.
type webAsset struct{ Type, Cache, Policy string }

// assetKinds are the kinds of file in web/ that are served, by extension.
var assetKinds = map[string]webAsset{
	".js":    {Type: "text/javascript; charset=utf-8"},
	".css":   {Type: "text/css; charset=utf-8"},
	".woff2": {Type: "font/woff2"},
	".html":  {Type: "text/html; charset=utf-8"},
	".wasm":  {Type: "application/wasm"},
	".svg":   {Type: "image/svg+xml"},
	".webp":  {Type: "image/webp"},
}

const immutableCache = "public, max-age=31536000, immutable"

var hashedAsset = regexp.MustCompile(`^assets/(?:.*/)?[^/]+-[A-Za-z0-9_-]{8,}\.[A-Za-z0-9]+$`)

// workerPolicy is the policy of the SQLite worker, the only file that may
// compile WebAssembly. The page itself keeps script-src 'self'.
var workerPolicy = strings.Replace(appPolicy, "script-src 'self';", "script-src 'self' 'wasm-unsafe-eval';", 1)

// assetFor says how the file name of web/ is served, and false when it is not.
func assetFor(name string) (webAsset, bool) {
	kind, known := assetKinds[path.Ext(name)]
	if name == "index.html" {
		kind.Cache = "no-cache"
	} else if hashedAsset.MatchString(name) {
		kind.Cache = immutableCache
	}
	if name == "assets/logs-worker.js" {
		kind.Policy = workerPolicy
	}
	return kind, known
}

// serveAsset answers a request for a file of web/dist. address is the path below the
// base path, and / is the page itself. It reports false for anything else,
// folders included, so nothing lists a folder.
func serveAsset(w http.ResponseWriter, r *http.Request, address string) bool {
	if r.Method != "GET" && r.Method != "HEAD" {
		return false
	}
	name := strings.TrimPrefix(address, "/")
	switch {
	case address == "/":
		name = "index.html"
	case name == "index.html" || path.Clean(address) != address || !fs.ValidPath(name):
		return false
	}
	kind, known := assetFor(name)
	if !known {
		return false
	}
	file, err := assets.Open("web/dist/" + name)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	content, seeks := file.(io.ReadSeeker)
	if err != nil || !info.Mode().IsRegular() || !seeks {
		return false
	}
	w.Header().Set("Content-Type", kind.Type)
	if kind.Cache != "" {
		w.Header().Set("Cache-Control", kind.Cache)
	}
	if kind.Policy != "" {
		w.Header().Set("Content-Security-Policy", kind.Policy)
	}
	http.ServeContent(w, r, name, time.Time{}, content)
	return true
}
