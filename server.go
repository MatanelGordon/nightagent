package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

func respond(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}
func apiError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

const maxRequestBytes = 8 << 20

func readJSON(w http.ResponseWriter, r *http.Request, value any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(value); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("expected a single JSON value")
	}
	return nil
}
func cloneConfig(values config) config {
	result := config{}
	for section, keys := range values {
		result[section] = map[string]any{}
		for key, v := range keys {
			result[section][key] = v
		}
	}
	return result
}
func equalSecret(a, b string) bool {
	ah, bh := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ah[:], bh[:]) == 1
}
func (e *engine) handler() http.Handler {
	e.mu.Lock()
	base := e.s.str("server", "base_path") // A save keeps it until the restart.
	e.mu.Unlock()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && r.Method == "GET" {
			e.health(w)
			return
		}
		if serveFavicon(w, r, base) {
			return
		}
		start := time.Now()
		answer := &answerWriter{ResponseWriter: w, status: http.StatusOK}
		if quiet := e.route(answer, r, base); !quiet {
			events.emit(requestHandled, where{}, fmt.Sprintf("%s %s answered %d", r.Method, r.URL.Path, answer.status),
				fields{"method": r.Method, "path": r.URL.Path, "status": answer.status, "duration_ms": time.Since(start).Milliseconds()})
		}
	})
}

// serveFavicon answers /favicon.svg and /favicon.ico before the password
// check, because a browser asks for the icon on the sign-in screen too.
func serveFavicon(w http.ResponseWriter, r *http.Request, base string) bool {
	if r.Method != "GET" && r.Method != "HEAD" {
		return false
	}
	if p := r.URL.Path; p != base+"/favicon.svg" && p != base+"/favicon.ico" {
		return false
	}
	b, err := assets.ReadFile("web/favicon.svg")
	if err != nil {
		http.NotFound(w, r)
		return true
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", appPolicy)
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Write(b)
	return true
}

func (e *engine) health(w http.ResponseWriter) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fault != nil {
		apiError(w, 503, errors.New("run state unavailable"))
		return
	}
	respond(w, map[string]string{"status": "ok"})
}

// route answers one request. It reports whether request.handled leaves the
// request out: polls, log reads, live views and static files.
func (e *engine) route(w *answerWriter, r *http.Request, base string) (quiet bool) {
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	if r.URL.Path == base+"/mcp" { // It has tokens of its own instead of the login.
		e.serveMCP(w, r, s)
		return true
	}
	if !authorized(w, r, s) {
		return false
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", appPolicy)
	if base != "" && r.URL.Path == base {
		http.Redirect(w, r, base+"/", http.StatusTemporaryRedirect)
		return false
	}
	if base != "" && !strings.HasPrefix(r.URL.Path, base+"/") {
		http.NotFound(w, r)
		return false
	}
	path := strings.TrimPrefix(r.URL.Path, base)
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if r.Method != "GET" && r.Method != "HEAD" {
		filesPut := r.Method == "PUT" && len(parts) >= 5 && parts[0] == "api" && parts[1] == "prompts" && parts[3] == "files"
		contentType := "application/json"
		if filesPut {
			contentType = "application/octet-stream"
		}
		actual, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || actual != contentType {
			apiError(w, 415, fmt.Errorf("%s required", contentType))
			return false
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			apiError(w, 403, errors.New("cross-site request"))
			return false
		}
	}
	switch {
	case len(parts) == 5 && parts[0] == "api" && parts[1] == "log" && r.Method == "GET" && parts[4] == "stream":
		e.stream(w.ResponseWriter, r, parts[2], parts[3])
		return true
	case len(parts) >= 2 && parts[0] == "api" && parts[1] == "logs": // Reads files, so not under the lock of api().
		e.logsAPI(w, r, parts[2:])
		return true
	}
	if view := e.runView(parts); view != nil && r.Method == "GET" {
		e.readRuns(w, r, view)
		return polled(r.Method, parts, w.status)
	}
	if strings.HasPrefix(path, "/api/") {
		e.api(w, r, parts[1:])
		return polled(r.Method, parts, w.status)
	}
	if servePage(w, r, s, base, parts) {
		return false
	}
	if path == "/theme.css" && (r.Method == "GET" || r.Method == "HEAD") {
		serveTheme(w, r, s)
		return true
	}
	if serveAsset(w, r, path) {
		return true
	}
	// A stale browser tab may still ask for a file from an earlier UI build.
	// It remains a 404, but like any other static request it stays out of the
	// request log.
	if _, static := assetFor(strings.TrimPrefix(path, "/")); static {
		http.NotFound(w, r)
		return true
	}
	http.NotFound(w, r)
	return false
}

// polled says whether an open page asks for this again every few seconds: the
// status of the runs, an open run older than those, the lists of the Prompts
// and Schedules pages, and the status and runs of an open schedule (events.md:
// not for status polling). A run that is not there is a 4xx answer, which
// events.md keeps at debug.
func polled(method string, parts []string, status int) bool {
	if method != "GET" || len(parts) < 2 || parts[0] != "api" {
		return false
	}
	switch {
	case len(parts) == 2:
		return parts[1] == "status" || parts[1] == "prompts" || parts[1] == "schedules" || parts[1] == "queue" || parts[1] == "sources"
	case len(parts) == 3:
		return parts[1] == "runs" && status == http.StatusOK || parts[1] == "queue" && parts[2] == "waiting"
	case len(parts) == 4 && parts[1] == "schedules":
		return parts[3] == "status" || parts[3] == "runs"
	case len(parts) == 4 && parts[1] == "sources":
		return parts[3] == "prompts"
	}
	return false
}

// authorized checks the login, if one is set. Wrong credentials are a
// login.refused; a browser that sent none is only asked for them.
func authorized(w http.ResponseWriter, r *http.Request, s *settings) bool {
	user, password := s.str("server", "username"), s.str("server", "password")
	if user == "" {
		return true
	}
	u, p, sent := r.BasicAuth()
	if sent && equalSecret(u, user) && equalSecret(p, password) {
		return true
	}
	if sent {
		address := remoteHost(r)
		events.emit(loginRefused, where{}, "A wrong name or password was sent from "+address, fields{"address": address, "err": "wrong name or password"})
	}
	w.Header().Set("WWW-Authenticate", `Basic realm="NightAgent"`)
	http.Error(w, "Authentication required", 401)
	return false
}

func (e *engine) api(w http.ResponseWriter, r *http.Request, parts []string) {
	w.Header().Set("Cache-Control", "no-store")
	if len(parts) == 2 && parts[0] == "test" && r.Method == "POST" {
		e.mu.Lock()
		s := e.s
		e.mu.Unlock()
		switch parts[1] {
		case "harness", "claude": // claude is the name from earlier releases
			testHarnessAPI(w, r, s)
			return
		case "vllm":
			testModelAPI(w, r, s)
			return
		}
	}
	if len(parts) == 2 && parts[0] == "settings" && parts[1] == "assist" { // The model call must not hold the engine lock.
		e.settingsAssistAPI(w, r)
		return
	}
	if len(parts) > 0 && parts[0] == "sources" { // Source handlers perform their own bounded I/O.
		e.sourcesAPI(w, r, parts[1:])
		return
	}
	if len(parts) > 0 && parts[0] == "connect" {
		e.connectAPI(w, r, parts[1:])
		return
	}
	if len(parts) > 0 && parts[0] == "models" {
		e.modelsAPI(w, r, parts[1:])
		return
	}
	if len(parts) > 0 && parts[0] == "schedules" { // These handlers take the engine lock only briefly.
		e.scheduleAPI(w, r, parts[1:])
		return
	}
	if len(parts) > 0 && parts[0] == "history" { // These read the archive outside the engine lock.
		e.historyAPI(w, r, parts[1:])
		return
	}
	if len(parts) > 0 && parts[0] == "queue" { // Queue handlers take the engine lock only for state changes.
		e.queueAPI(w, r, parts[1:])
		return
	}
	if len(parts) > 0 && parts[0] == "folders" { // These look at folders that may not answer.
		e.foldersAPI(w, r, parts[1:])
		return
	}
	if len(parts) > 0 && parts[0] == "output-note" { // This reads a file that may be on a share that does not answer.
		e.outputNoteAPI(w, r, parts[1:])
		return
	}
	if len(parts) > 0 && parts[0] == "projects" { // These read a file and look at folders that may not answer.
		e.projectsAPI(w, r, parts[1:])
		return
	}
	if len(parts) > 0 && parts[0] == "fs" {
		e.fsAPI(w, r, parts[1:])
		return
	}
	if len(parts) == 1 && parts[0] == "themes" && r.Method == "GET" { // It reads files, so not under the engine lock.
		e.mu.Lock()
		s := e.s
		e.mu.Unlock()
		themesAPI(w, r, s)
		return
	}
	if len(parts) == 1 && parts[0] == "settings" && r.Method == "GET" { // It looks at a folder that may not answer.
		e.readSettings(w, r)
		return
	}
	if len(parts) == 1 && parts[0] == "settings" && r.Method == "PUT" {
		done, ok := e.settleFolders(w, r)
		defer done()
		if !ok {
			return
		}
		// A save checks the output folder under the lock. When the disk of the
		// saved one hangs, the wait is here and the look under the lock is refused
		// at once. Another folder that this save names is still waited for there,
		// for one look.
		_, _ = e.outputProblemsNow(r.Context())
	}
	if len(parts) >= 3 && parts[0] == "prompts" && parts[2] == "files" {
		e.filesAPI(w, r, "prompt", parts[1:])
		return
	}
	if len(parts) > 0 && parts[0] == "prompts" {
		e.defaultSourcePromptsAPI(w, r, parts[1:])
		return
	}
	if len(parts) == 1 && parts[0] == "runs" && r.Method == "POST" {
		e.postRuns(w, r)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.s
	key := strings.Join(parts, "/")
	switch {
	case len(parts) == 4 && parts[0] == "runs" && parts[3] == "copy" && r.Method == "POST":
		var input struct{}
		if err := readScheduleBody(w, r, &input); err != nil {
			respondError(w, r, err)
			return
		}
		publish, err := e.copyNow(parts[1], parts[2], time.Now())
		if err != nil {
			respondError(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		respond(w, map[string]any{"publish": publish})
		return
	case len(parts) >= 3 && parts[0] == "runs" && r.Method == "POST":
		run := e.getRun(parts[1])
		if run == nil {
			apiError(w, 404, errors.New("run not found"))
			return
		}
		var step *step
		if len(parts) == 4 {
			step = run.getStep(parts[2])
			if step == nil {
				apiError(w, 404, errors.New("step not found"))
				return
			}
		}
		if len(parts) > 4 {
			http.NotFound(w, r)
			return
		}
		if err := e.control(run, step, parts[len(parts)-1]); err != nil {
			apiError(w, 409, err)
			return
		}
		respond(w, run)
		return
	case key == "settings" && r.Method == "PUT":
		e.saveSettings(w, r, s)
		return
	}
	apiError(w, 404, errors.New("endpoint not found"))
}
