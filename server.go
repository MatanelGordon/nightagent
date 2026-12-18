package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

//go:embed web
var assets embed.FS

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
	base := e.s.str("server", "base_path")
	static, _ := fs.Sub(assets, "web")
	files := http.FileServer(http.FS(static))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && r.Method == "GET" {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.fault != nil {
				apiError(w, 503, errors.New("run state unavailable"))
				return
			}
			respond(w, map[string]string{"status": "ok"})
			return
		}
		e.mu.Lock()
		s := e.s
		e.mu.Unlock()
		user, password := s.str("server", "username"), s.str("server", "password")
		if user != "" {
			u, p, ok := r.BasicAuth()
			if !ok || !equalSecret(u, user) || !equalSecret(p, password) {
				w.Header().Set("WWW-Authenticate", `Basic realm="NightAgent"`)
				http.Error(w, "Authentication required", 401)
				return
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		if base != "" && r.URL.Path == base {
			http.Redirect(w, r, base+"/", http.StatusTemporaryRedirect)
			return
		}
		if base != "" && !strings.HasPrefix(r.URL.Path, base+"/") {
			http.NotFound(w, r)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, base)
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if r.Method != "GET" && r.Method != "HEAD" {
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
				apiError(w, 415, errors.New("application/json required"))
				return
			}
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
				apiError(w, 403, errors.New("cross-site request"))
				return
			}
		}
		if len(parts) == 5 && parts[0] == "api" && parts[1] == "log" && r.Method == "GET" && parts[4] == "stream" {
			e.stream(w, r, parts[2], parts[3])
			return
		}
		if strings.HasPrefix(path, "/api/") {
			e.api(w, r, parts[1:])
			return
		}
		if len(parts) == 3 && (parts[0] == "responses" || parts[0] == "results") {
			if !safeName(parts[1]) || !safeName(parts[2]) {
				http.NotFound(w, r)
				return
			}
			ext := map[string]string{"responses": ".html", "results": ".md"}[parts[0]]
			if filepath.Ext(parts[2]) != ext && !(parts[0] == "results" && filepath.Ext(parts[2]) == ".diff") {
				http.NotFound(w, r)
				return
			}
			location := filepath.Join(s.folder(parts[0]), parts[1], parts[2])
			info, err := os.Lstat(location)
			if err != nil || !info.Mode().IsRegular() {
				http.NotFound(w, r)
				return
			}
			if ext == ".md" {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			}
			http.ServeFile(w, r, location)
			return
		}
		if path == "/" || path == "/app.js" || path == "/schedules.js" || path == "/style.css" || strings.HasPrefix(path, "/fonts/") {
			http.StripPrefix(base, files).ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})
}
func (e *engine) api(w http.ResponseWriter, r *http.Request, parts []string) {
	w.Header().Set("Cache-Control", "no-store")
	if len(parts) == 2 && parts[0] == "test" && r.Method == "POST" {
		e.mu.Lock()
		s := e.s
		e.mu.Unlock()
		start := time.Now()
		switch parts[1] {
		case "harness", "claude": // claude is the name from earlier releases
			out, err := testHarness(r.Context(), s)
			if err != nil {
				apiError(w, 502, err)
				return
			}
			respond(w, map[string]any{"harness": harnessName(s), "result": out, "latency_ms": time.Since(start).Milliseconds()})
			return
		case "vllm":
			out, err := testModel(r.Context(), s)
			if err != nil {
				apiError(w, 502, err)
				return
			}
			respond(w, map[string]any{"result": out, "model": s.str("report", "model"), "latency_ms": time.Since(start).Milliseconds()})
			return
		}
	}
	if parts[0] == "schedules" { // These handlers take the engine lock only briefly.
		e.scheduleAPI(w, r, parts[1:])
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.s
	key := strings.Join(parts, "/")
	switch {
	case key == "status" && r.Method == "GET":
		runs, err := e.recentRuns(r.URL.Query().Get("limit"))
		if err != nil {
			respondError(w, err)
			return
		}
		respond(w, map[string]any{"runs": runs, "next": s.next(time.Now()), "timezone": s.str("schedule", "timezone"), "pattern": s.str("chains", "pattern"), "healthy": e.fault == nil, "schedule": s.values["schedule"], "recurring": e.recurringOverview(time.Now())})
		return
	case key == "runs" && r.Method == "GET":
		items, next, err := page(e.runs, func(r *run) string { return r.ID }, r.URL.Query())
		if err != nil {
			respondError(w, err)
			return
		}
		respond(w, map[string]any{"items": items, "next_cursor": next})
		return
	case len(parts) == 2 && parts[0] == "runs" && r.Method == "GET":
		run := e.getRun(parts[1])
		if run == nil {
			apiError(w, 404, errors.New("run not found"))
			return
		}
		respond(w, run)
		return
	case key == "runs" && r.Method == "POST":
		run, err := e.start(time.Now())
		if err != nil {
			apiError(w, 409, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		respond(w, run)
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
	case key == "prompts" && r.Method == "GET":
		list, err := scanPrompts(s, s.folder("inbox"))
		if err != nil {
			apiError(w, 500, err)
			return
		}
		respond(w, list)
		return
	case key == "prompts/reorder" && r.Method == "POST":
		var input struct{ First, Second string }
		if err := readJSON(w, r, &input); err != nil {
			apiError(w, 400, err)
			return
		}
		if err := swapPrompts(s, input.First, input.Second); err != nil {
			apiError(w, 409, err)
			return
		}
		respond(w, map[string]bool{"ok": true})
		return
	case len(parts) == 2 && parts[0] == "prompts":
		e.promptAPI(w, r, parts[1])
		return
	case key == "settings" && r.Method == "GET":
		respond(w, e.settingsView())
		return
	case key == "settings" && r.Method == "PUT":
		var input config
		if err := readJSON(w, r, &input); err != nil {
			apiError(w, 400, err)
			return
		}
		for key := range input["claude"] {
			if _, both := input["harness"][key]; both {
				apiError(w, 400, fmt.Errorf("claude.%s is the old name of harness.%s; send only harness.%s", key, key, key))
				return
			}
		}
		input = currentNames(input)
		stored := cloneConfig(e.pending.stored)
		for section, keys := range input {
			for key, v := range keys {
				if s.env[section+"."+key] != "" || ((section == "report" && key == "token" || section == "server" && key == "password") && v == "••••••••") {
					delete(keys, key)
				}
			}
		}
		if allowed, ok := input["recurring"]["scripts_enabled"]; ok && allowed != s.flag("recurring", "scripts_enabled") {
			apiError(w, 400, errors.New("recurring.scripts_enabled can only be changed in the configuration file or environment"))
			return
		}
		if err := merge(stored, input); err != nil {
			apiError(w, 400, err)
			return
		}
		next, err := effective(s.file, stored)
		if err != nil {
			apiError(w, 400, err)
			return
		}
		b, err := yaml.Marshal(stored)
		if err == nil {
			err = atomic(s.file, b, 0600)
		}
		if err != nil {
			apiError(w, 500, err)
			return
		}
		restart := false
		active := cloneConfig(stored)
		for _, section := range []string{"folders", "server"} {
			for key, v := range next.values[section] {
				requiresRestart := section == "folders" && key != "snapshot" && key != "run_id_format" || section == "server" && key != "username" && key != "password"
				if requiresRestart && v != s.values[section][key] {
					restart = true
					active[section][key] = s.stored[section][key]
				}
			}
		}
		runtime, err := effective(s.file, active)
		if err != nil {
			apiError(w, 500, err)
			return
		}
		e.s = runtime
		e.pending = next
		if e.recurring != nil {
			e.recurring.refresh(time.Now())
		}
		e.notify()
		view := e.settingsView()
		view["restart_required"] = restart
		respond(w, view)
		return
	}
	apiError(w, 404, errors.New("endpoint not found"))
}
func (e *engine) settingsView() map[string]any {
	view := settingsView(e.pending)
	restart := false
	for _, section := range []string{"folders", "server"} {
		for key, v := range e.pending.values[section] {
			if v != e.s.values[section][key] {
				restart = true
			}
		}
	}
	view["restart_required"] = restart
	return view
}
func settingsView(s *settings) map[string]any {
	values := cloneConfig(s.values)
	for _, key := range [][2]string{{"report", "token"}, {"server", "password"}} {
		if values[key[0]][key[1]] != "" {
			values[key[0]][key[1]] = "••••••••"
		}
	}
	return map[string]any{"values": values, "environment": s.env, "harness_presets": harnessPresets()}
}
func (e *engine) promptAPI(w http.ResponseWriter, r *http.Request, name string) {
	if !safeName(name) {
		apiError(w, 400, errors.New("invalid prompt filename"))
		return
	}
	dir := e.s.folder("inbox")
	path := filepath.Join(dir, name)
	info, existsErr := os.Lstat(path)
	exists := existsErr == nil && info.Mode().IsRegular()
	if existsErr == nil && !exists {
		apiError(w, 400, errors.New("prompt must be a regular file"))
		return
	}
	var err error
	switch r.Method {
	case "GET":
		var b []byte
		b, err = os.ReadFile(path)
		if err == nil {
			respond(w, map[string]string{"name": name, "content": string(b)})
			return
		}
	case "PUT":
		var input struct{ Content, Original string }
		if err = readJSON(w, r, &input); err == nil {
			if input.Original != "" && input.Original != name {
				if !safeName(input.Original) || exists {
					apiError(w, 409, errors.New("invalid rename or target already exists"))
					return
				}
				oldPath := filepath.Join(dir, input.Original)
				if info, oldErr := os.Lstat(oldPath); oldErr != nil || !info.Mode().IsRegular() {
					apiError(w, 404, errors.New("original prompt not found"))
					return
				}
				if err = atomic(path, []byte(input.Content), 0640); err == nil {
					if err = os.Remove(oldPath); err != nil {
						os.Remove(path)
					}
				}
			} else if input.Original == "" && exists {
				apiError(w, 409, errors.New("prompt already exists"))
				return
			} else if input.Original != "" && !exists {
				apiError(w, 404, errors.New("original prompt no longer exists"))
				return
			} else {
				err = atomic(path, []byte(input.Content), 0640)
			}
		}
	case "DELETE":
		err = os.Remove(path)
	default:
		apiError(w, 405, errors.New("method not allowed"))
		return
	}
	if err != nil {
		apiError(w, 400, err)
		return
	}
	respond(w, map[string]bool{"ok": true})
}
func swapPrompts(s *settings, first, second string) error {
	if !safeName(first) || !safeName(second) || first == second {
		return errors.New("select two distinct prompt files")
	}
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	a, b := pattern.FindStringSubmatchIndex(first), pattern.FindStringSubmatchIndex(second)
	if a == nil || b == nil || a[2] < 0 || b[2] < 0 {
		return errors.New("filenames must match the chain pattern")
	}
	dir := s.folder("inbox")
	firstPath, secondPath := filepath.Join(dir, first), filepath.Join(dir, second)
	for _, path := range []string{firstPath, secondPath} {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("prompt must be a regular file")
		}
	}
	newFirst := first[:a[2]] + second[b[2]:b[3]] + first[a[3]:]
	newSecond := second[:b[2]] + first[a[2]:a[3]] + second[b[3]:]
	if !safeName(newFirst) || !safeName(newSecond) || newFirst == newSecond {
		return errors.New("cannot reorder these names")
	}
	for _, name := range []string{newFirst, newSecond} {
		if name == first || name == second {
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("reorder target %s already exists or is inaccessible", name)
		}
	}
	tmp, err := os.MkdirTemp(dir, ".reorder-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	tmpA, tmpB := filepath.Join(tmp, "first"), filepath.Join(tmp, "second")
	if err = os.Rename(firstPath, tmpA); err != nil {
		return err
	}
	if err = os.Rename(secondPath, tmpB); err != nil {
		os.Rename(tmpA, firstPath)
		return err
	}
	if err = os.Rename(tmpA, filepath.Join(dir, newFirst)); err != nil {
		os.Rename(tmpA, firstPath)
		os.Rename(tmpB, secondPath)
		return err
	}
	if err = os.Rename(tmpB, filepath.Join(dir, newSecond)); err != nil {
		os.Rename(filepath.Join(dir, newFirst), firstPath)
		os.Rename(tmpB, secondPath)
		return err
	}
	return nil
}
func (e *engine) stream(w http.ResponseWriter, r *http.Request, id, name string) {
	e.mu.Lock()
	run := e.getRun(id)
	valid := run != nil && run.getStep(name) != nil
	root := e.s.folder("results")
	e.mu.Unlock()
	if !valid {
		http.NotFound(w, r)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	path := filepath.Join(root, id, ".state", name+".log")
	offset := int64(0)
	fmt.Sscanf(r.Header.Get("Last-Event-ID"), "%d", &offset)
	if offset < 0 {
		offset = 0
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	heartbeat := time.NewTicker(12 * time.Second)
	defer heartbeat.Stop()
	for {
		if file, err := os.Open(path); err == nil {
			file.Seek(offset, io.SeekStart)
			b, _ := io.ReadAll(io.LimitReader(file, 64<<10))
			file.Close()
			if len(b) > 0 {
				offset += int64(len(b))
				data, _ := json.Marshal(string(b))
				if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", offset, data); err != nil {
					return
				}
				flusher.Flush()
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-e.stop:
			return
		case <-tick.C:
		case <-heartbeat.C:
			fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		}
	}
}

func testHarness(ctx context.Context, s *settings) (string, error) {
	args, err := commandArgs(s, prompt{Body: "Reply with exactly NIGHTAGENT_OK."}, "")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, min(s.duration("harness", "timeout"), 45*time.Second))
	defer cancel()
	o := execute(ctx, args, s.path(s.str("harness", "workdir")), os.Environ(), func(string) {}, func(string) {})
	if o.err != nil {
		return "", fmt.Errorf("%w: %s", o.err, o.diagnostics)
	}
	return o.answer, nil
}
func testModel(ctx context.Context, s *settings) (string, error) {
	model := newReportModel(s)
	defer model.client.CloseIdleConnections()
	return model.complete(ctx, "Reply with exactly NIGHTAGENT_OK.")
}
