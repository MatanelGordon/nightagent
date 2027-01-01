package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Pages opened by the browser: reports and night overviews from responses/, raw
// results, and answers in which Claude wrote a whole HTML document.

const (
	appPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"
	// claudePolicy lets a page Claude wrote run its own inline code, but in an
	// origin of its own: it cannot call the API, read the app, or load anything.
	claudePolicy = "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"
)

// outsideLinks opens links to other sites in a new tab. In the viewer's frame the app's own policy
// would block them and leave a browser error in place of the page.
const outsideLinks = `<script>addEventListener("click",function(e){var a=e.target.closest&&e.target.closest("a[href]");if(a&&/^https?:$/.test(a.protocol)&&a.host!==location.host){a.target="_blank";a.rel="noopener"}},true)</script>`

// framedPolicy is the app's policy for documents the app shows in its viewer.
var framedPolicy = strings.Replace(appPolicy, "frame-ancestors 'none'", "frame-ancestors 'self'", 1)

var (
	htmlStart   = regexp.MustCompile(`(?i)^<(?:!doctype html|html)[\s>]`)
	fencedHTML  = regexp.MustCompile("(?ms)^\x60\x60\x60html?[ \t]*\r?\n(.*?)\r?\n\x60\x60\x60[ \t]*\r?$")
	resultTypes = map[string]string{".md": "text/plain; charset=utf-8", ".diff": "text/plain; charset=utf-8"}
)

// htmlPage returns the HTML document in an answer, or "" if it holds none. The
// document is the whole answer or the first ```html block that is a full page.
func htmlPage(answer string) string {
	if whole := strings.TrimSpace(answer); htmlStart.MatchString(whole) {
		return whole
	}
	for _, block := range fencedHTML.FindAllStringSubmatch(answer, -1) {
		if page := strings.TrimSpace(block[1]); htmlStart.MatchString(page) {
			return page
		}
	}
	return ""
}

// resultHasPage says whether the answer of a step holds an HTML page. An answer
// that does not exist holds none; any other error is returned.
func resultHasPage(s *settings, id, name string) (bool, error) {
	answer, err := os.ReadFile(filepath.Join(s.folder("results"), id, outputName(name, ".md")))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && htmlPage(string(answer)) != "", err
}

// servePage answers the /responses, /results and /pages routes. It reports
// false when parts belong to another route.
func servePage(w http.ResponseWriter, r *http.Request, s *settings, base string, parts []string) bool {
	switch parts[0] {
	case "responses":
		serveResponse(w, r, s, base, parts[1:])
	case "results":
		serveResult(w, r, s, parts[1:])
	case "pages":
		serveClaudePage(w, r, s, parts[1:])
	default:
		return false
	}
	return true
}

func serveResponse(w http.ResponseWriter, r *http.Request, s *settings, base string, parts []string) {
	name := "index.html"
	switch {
	case len(parts) == 0:
		// The Reports page is gone: a run and its steps hold the reports.
		http.Redirect(w, r, base+"/#runs", http.StatusFound)
		return
	case len(parts) == 2:
		name = parts[1]
	case len(parts) != 1:
		notStored(w)
		return
	}
	if filepath.Ext(name) != ".html" {
		notStored(w)
		return
	}
	location, err := regularFile(s.folder("responses"), parts[0], name)
	if err != nil {
		notServed(w, r, err)
		return
	}
	// Links in the overview are relative, so it needs the trailing slash.
	if len(parts) == 1 && !strings.HasSuffix(r.URL.Path, "/") {
		http.Redirect(w, r, r.URL.EscapedPath()+"/", http.StatusFound)
		return
	}
	serveFile(w, r, location, "text/html; charset=utf-8")
}

func serveResult(w http.ResponseWriter, r *http.Request, s *settings, parts []string) {
	if len(parts) != 2 || resultTypes[filepath.Ext(parts[1])] == "" {
		notStored(w)
		return
	}
	location, err := regularFile(s.folder("results"), parts[0], parts[1])
	if err != nil {
		notServed(w, r, err)
		return
	}
	serveFile(w, r, location, resultTypes[filepath.Ext(parts[1])])
}

func serveClaudePage(w http.ResponseWriter, r *http.Request, s *settings, parts []string) {
	if len(parts) != 2 || filepath.Ext(parts[1]) != ".html" {
		notStored(w)
		return
	}
	location, err := regularFile(s.folder("results"), parts[0], outputName(parts[1], ".md"))
	var answer []byte
	if err == nil {
		answer, err = os.ReadFile(location)
	}
	if err != nil {
		notServed(w, r, err)
		return
	}
	page := htmlPage(string(answer))
	if page == "" {
		notStored(w)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", claudePolicy)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(page+"\n"+outsideLinks))
}

// notStored is a 404 the viewer can show. The app's own policy would leave a blank frame.
func notStored(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", framedPolicy)
	http.Error(w, "This file does not exist. Claude may have stopped before it answered, or the file was removed from the share.", http.StatusNotFound)
}

// notServed answers a file that could not be served with notStored. Unless the
// file does not exist or was refused, the share has a problem, and that is a
// request.failed.
func notServed(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, errRefused) {
		failedRequest(r, http.StatusNotFound, err)
	}
	notStored(w)
}

// errRefused is a file that is never served: a hidden name, a link or a folder.
var errRefused = errors.New("this file is not served")

// regularFile joins root, run and name. It refuses hidden names, symlinks and
// folders with errRefused.
func regularFile(root, run, name string) (string, error) {
	if !safeName(run) || !safeName(name) {
		return "", errRefused
	}
	location := filepath.Join(root, run, name)
	info, err := os.Lstat(location)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errRefused
	}
	return location, nil
}

// serveFile sends one file. http.ServeFile cannot be used for index.html: it
// redirects that name to the folder.
func serveFile(w http.ResponseWriter, r *http.Request, location, contentType string) {
	file, err := os.Open(location)
	if err != nil {
		notServed(w, r, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		notServed(w, r, err)
		return
	}
	// Reports are written again in place, so a browser must ask before it shows a copy.
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, info.ModTime().UnixNano(), info.Size()))
	w.Header().Set("Content-Security-Policy", framedPolicy)
	w.Header().Set("Content-Type", contentType)
	http.ServeContent(w, r, "", info.ModTime(), file)
}

// runView selects what a GET request about runs returns, or nil for another route.
func (e *engine) runView(parts []string) func(*http.Request) (any, error) {
	switch path := strings.Join(parts, "/"); {
	case path == "api/status":
		return e.statusView
	case path == "api/runs":
		return e.runsView
	case len(parts) == 3 && strings.HasPrefix(path, "api/runs/"):
		return func(*http.Request) (any, error) {
			if run := e.getRun(parts[2]); run != nil {
				return e.viewOfRun(run), nil
			}
			return nil, newScheduleError(http.StatusNotFound, "not_found", "run not found")
		}
	}
	return nil
}

func (e *engine) statusView(r *http.Request) (any, error) {
	start := e.startView(r.Context())
	runs, err := e.recentRuns(r.URL.Query().Get("limit"))
	if err != nil {
		return nil, err
	}
	s, now := e.s, time.Now()
	queue := map[string]int{"entries": len(e.queue.Entries), "chains": len(e.queue.Chains), "joins": 0}
	for _, entry := range e.queue.Entries {
		if len(entry.After) > 1 {
			queue["joins"]++
		}
	}
	view := map[string]any{"runs": e.viewsOfRuns(runs), "timezone": s.str("schedule", "timezone"), "pattern": s.str("chains", "pattern"), "healthy": e.fault == nil, "schedule": s.values["schedule"], "recurring": e.recurringOverview(now), "queue": queue, "start": start}
	if e.dataAtRisk(r.Context(), s) {
		view["data_at_risk"] = true
	}
	nightly, next := e.nightlyView(now)
	view["nightly"], view["hours"] = nightly, hoursView(s, now)
	if nightly.OK {
		view["next"] = next
	}
	return view, nil
}

func (e *engine) runsView(r *http.Request) (any, error) {
	items, next, err := page(e.runs, func(r *run) string { return r.ID }, r.URL.Query())
	return map[string]any{"items": e.viewsOfRuns(items), "next_cursor": next}, err
}

// readRuns answers the UI's poll and its requests for older runs. It encodes
// under the lock and writes after it, so a slow browser cannot hold up the runs.
func (e *engine) readRuns(w http.ResponseWriter, r *http.Request, view func(*http.Request) (any, error)) {
	e.mu.Lock()
	value, err := view(r)
	var body []byte
	if err == nil {
		body, err = json.Marshal(value)
	}
	e.mu.Unlock()
	if err != nil {
		respondError(w, r, err)
		return
	}
	tag := fmt.Sprintf(`"%x"`, sha256.Sum256(body))
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}
