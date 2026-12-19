package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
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
	base := e.s.str("server", "base_path")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && r.Method == "GET" {
			e.health(w)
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
// request out: status polls, log reads, live views and static files.
func (e *engine) route(w *answerWriter, r *http.Request, base string) (quiet bool) {
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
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
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			apiError(w, 415, errors.New("application/json required"))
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
		return path == "/api/status"
	}
	if strings.HasPrefix(path, "/api/") {
		e.api(w, r, parts[1:])
		return false
	}
	if servePage(w, r, s, base, parts) {
		return false
	}
	if serveAsset(w, r, path) {
		return true
	}
	http.NotFound(w, r)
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
	if parts[0] == "schedules" { // These handlers take the engine lock only briefly.
		e.scheduleAPI(w, r, parts[1:])
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.s
	key := strings.Join(parts, "/")
	switch {
	case key == "runs" && r.Method == "POST":
		run, err := e.trigger("manual", time.Now())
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
			failedRequest(r, 500, err)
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
			var wrong wrongInput
			if !errors.As(err, &wrong) {
				promptFailed(input.First, "reorder", err)
			}
			apiError(w, 409, err)
			return
		}
		events.emit(promptReordered, where{}, fmt.Sprintf("The prompts %s and %s changed places", input.First, input.Second), fields{"first": input.First, "second": input.Second})
		respond(w, map[string]bool{"ok": true})
		return
	case len(parts) == 2 && parts[0] == "prompts":
		e.promptAPI(w, r, parts[1])
		return
	case key == "settings" && r.Method == "GET":
		respond(w, e.settingsView())
		return
	case key == "settings" && r.Method == "PUT":
		e.saveSettings(w, r, s)
		return
	}
	apiError(w, 404, errors.New("endpoint not found"))
}

// saveSettings stores the settings that the browser sent. What needs no
// restart is used at once, by the log too. The caller holds e.mu.
func (e *engine) saveSettings(w http.ResponseWriter, r *http.Request, s *settings) {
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
		failedRequest(r, 500, err)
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
		failedRequest(r, 500, err)
		apiError(w, 500, err)
		return
	}
	changes := settingChanges(e.pending, next)
	e.s = runtime
	e.pending = next
	events.configure(runtime)
	if len(changes) > 0 {
		events.emit(settingsChanged, where{}, settingsMessage(changes, restart), fields{"changes": changes, "restart_required": restart})
	}
	if e.recurring != nil {
		e.recurring.refresh(time.Now())
	}
	e.notify()
	view := e.settingsView()
	view["restart_required"] = restart
	respond(w, view)
}

// settingChanges lists each setting that differs, as key, from and to, in the
// order of the keys. Secret values are hidden.
func settingChanges(before, after *settings) []map[string]any {
	var keys []string
	for _, values := range []config{before.values, after.values} {
		for section, settings := range values {
			for key := range settings {
				if name := section + "." + key; !slices.Contains(keys, name) {
					keys = append(keys, name)
				}
			}
		}
	}
	sort.Strings(keys)
	var changes []map[string]any
	for _, name := range keys {
		section, key, _ := strings.Cut(name, ".")
		from, to := before.values[section][key], after.values[section][key]
		if sameValue(from, to) {
			continue
		}
		if secretKey.MatchString(key) {
			from, to = hiddenValue(from), hiddenValue(to)
		}
		changes = append(changes, map[string]any{"key": name, "from": from, "to": to})
	}
	return changes
}

func sameValue(a, b any) bool {
	ab, aErr := json.Marshal(a)
	bb, bErr := json.Marshal(b)
	return aErr == nil && bErr == nil && string(ab) == string(bb)
}

// hiddenValue keeps only whether a secret is set.
func hiddenValue(value any) any {
	if fieldText(value) == "" {
		return value
	}
	return "[hidden]"
}

func settingsMessage(changes []map[string]any, restart bool) string {
	var keys []string
	for _, c := range changes {
		keys = append(keys, c["key"].(string))
	}
	message := fmt.Sprintf("Settings were saved: %s changed", strings.Join(keys, ", "))
	if restart {
		message += ". Some take effect after a restart"
	}
	return message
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
	switch r.Method {
	case "GET":
		b, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				failedRequest(r, 400, err)
			}
			apiError(w, 400, err)
			return
		}
		respond(w, map[string]string{"name": name, "content": string(b)})
	case "PUT":
		putPrompt(w, r, dir, name, exists)
	case "DELETE":
		if err := os.Remove(path); err != nil {
			if !errors.Is(err, fs.ErrNotExist) { // Otherwise the name was wrong.
				promptFailed(name, "delete", err)
			}
			apiError(w, 400, err)
			return
		}
		events.emit(promptDeleted, where{}, "The prompt "+name+" was deleted", fields{"file": name})
		respond(w, map[string]bool{"ok": true})
	default:
		apiError(w, 405, errors.New("method not allowed"))
	}
}

// putPrompt creates, changes or renames a prompt. original in the body is the
// name before a rename.
func putPrompt(w http.ResponseWriter, r *http.Request, dir, name string, exists bool) {
	var input struct{ Content, Original string }
	if err := readJSON(w, r, &input); err != nil {
		apiError(w, 400, err)
		return
	}
	saved := fields{"file": name, "created": !exists, "bytes": len(input.Content)}
	switch {
	case input.Original != "" && input.Original != name:
		if !safeName(input.Original) || exists {
			apiError(w, 409, errors.New("invalid rename or target already exists"))
			return
		}
		oldPath := filepath.Join(dir, input.Original)
		if info, oldErr := os.Lstat(oldPath); oldErr != nil || !info.Mode().IsRegular() {
			apiError(w, 404, errors.New("original prompt not found"))
			return
		}
		if err := renamePrompt(oldPath, filepath.Join(dir, name), input.Content); err != nil {
			promptFailed(input.Original, "rename", err)
			apiError(w, 400, err)
			return
		}
		saved["was"], saved["created"] = input.Original, false
	case input.Original == "" && exists:
		apiError(w, 409, errors.New("prompt already exists"))
		return
	case input.Original != "" && !exists:
		apiError(w, 404, errors.New("original prompt no longer exists"))
		return
	default:
		if err := atomic(filepath.Join(dir, name), []byte(input.Content), 0640); err != nil {
			promptFailed(name, "save", err)
			apiError(w, 400, err)
			return
		}
	}
	events.emit(promptSaved, where{}, "The prompt "+name+" was saved", saved)
	respond(w, map[string]bool{"ok": true})
}

// renamePrompt writes the prompt under its new name and removes the old one.
// If that fails, the new file goes again; if even that fails, the error says so.
func renamePrompt(oldPath, path, content string) error {
	if err := atomic(path, []byte(content), 0640); err != nil {
		return err
	}
	if err := os.Remove(oldPath); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

// promptFailed writes prompt.save_failed. action is save, rename, delete or reorder.
func promptFailed(file, action string, err error) {
	events.emit(promptSaveFailed, where{}, fmt.Sprintf("The prompt %s could not be changed (%s): %v", file, action, err), fields{"file": file, "action": action, "err": err})
}

// wrongInput is a mistake of the request, not a problem of the inbox.
type wrongInput struct{ error }

func (w wrongInput) Unwrap() error { return w.error }

func swapPrompts(s *settings, first, second string) error {
	if !safeName(first) || !safeName(second) || first == second {
		return wrongInput{errors.New("select two distinct prompt files")}
	}
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	a, b := pattern.FindStringSubmatchIndex(first), pattern.FindStringSubmatchIndex(second)
	if a == nil || b == nil || a[2] < 0 || b[2] < 0 {
		return wrongInput{errors.New("filenames must match the chain pattern")}
	}
	dir := s.folder("inbox")
	firstPath, secondPath := filepath.Join(dir, first), filepath.Join(dir, second)
	for _, path := range []string{firstPath, secondPath} {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return wrongInput{err}
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return wrongInput{errors.New("prompt must be a regular file")}
		}
	}
	newFirst := first[:a[2]] + second[b[2]:b[3]] + first[a[3]:]
	newSecond := second[:b[2]] + first[a[2]:a[3]] + second[b[3]:]
	if !safeName(newFirst) || !safeName(newSecond) || newFirst == newSecond {
		return wrongInput{errors.New("cannot reorder these names")}
	}
	for _, name := range []string{newFirst, newSecond} {
		if name == first || name == second {
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			return wrongInput{fmt.Errorf("reorder target %s already exists or is inaccessible", name)}
		}
	}
	return swapFiles(dir, firstPath, secondPath, filepath.Join(dir, newFirst), filepath.Join(dir, newSecond))
}

// swapFiles moves two prompts to their new names through a folder of its own.
// A failed step undoes the earlier ones, and a way back that fails is part of
// the error.
func swapFiles(dir, firstPath, secondPath, newFirst, newSecond string) error {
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
		return errors.Join(err, os.Rename(tmpA, firstPath))
	}
	if err = os.Rename(tmpA, newFirst); err != nil {
		return errors.Join(err, os.Rename(tmpA, firstPath), os.Rename(tmpB, secondPath))
	}
	if err = os.Rename(tmpB, newSecond); err != nil {
		return errors.Join(err, os.Rename(newFirst, firstPath), os.Rename(tmpB, secondPath))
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
		failedRequest(r, 500, errors.New("this connection cannot stream"))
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
	if offset == 0 {
		offset = tailOffset(path, r.URL.Query().Get("tail"))
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	heartbeat := time.NewTicker(12 * time.Second)
	defer heartbeat.Stop()
	reported := false // A view that cannot read the log says so once.
	for {
		b, err := readFrom(path, offset)
		if err != nil && !reported && !errors.Is(err, fs.ErrNotExist) { // A log that does not exist yet is normal.
			failedRequest(r, 200, err)
			reported = true
		}
		if b = wholeRunes(b); len(b) > 0 {
			offset += int64(len(b))
			data, _ := json.Marshal(string(b))
			if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", offset, data); err != nil {
				return
			}
			flusher.Flush()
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

// readFrom reads at most 64 KiB of a log from offset on.
func readFrom(path string, offset int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if _, err = file.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(file, 64<<10))
}

// tailOffset is where the last tail bytes of a log start, moved to the next
// line. Without a tail the log is read from the top.
func tailOffset(path, tail string) int64 {
	size, err := strconv.ParseInt(tail, 10, 64)
	if err != nil || size <= 0 {
		return 0
	}
	file, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() <= size {
		return 0
	}
	start := info.Size() - size
	line, _ := bufio.NewReader(io.NewSectionReader(file, start, size)).ReadSlice('\n')
	if len(line) == 0 || line[len(line)-1] != '\n' {
		return start
	}
	return start + int64(len(line))
}

// wholeRunes leaves out a character that is cut off at the end of b. The next read starts with it.
func wholeRunes(b []byte) []byte {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return b[:i]
			}
			break
		}
	}
	return b
}

// testHarnessAPI runs the harness once, for the Test button.
func testHarnessAPI(w http.ResponseWriter, r *http.Request, s *settings) {
	start := time.Now()
	o := testHarness(r.Context(), s)
	name := harnessName(s)
	if o.err != nil {
		if r.Context().Err() == nil { // Not when the browser went away.
			failed := fields{"harness": name, "duration_ms": time.Since(start).Milliseconds(), "err": o.err}
			if o.started && o.code >= 0 {
				failed["exit_code"] = o.code
			}
			if lines := lastLines(o.diagnostics, events.scrubber()); len(lines) > 0 {
				failed["last_lines"] = lines
			}
			events.emit(harnessTestFailed, where{}, "The test of the harness "+name+" failed: "+o.err.Error(), failed)
		}
		err := o.err
		if o.started {
			err = fmt.Errorf("%w: %s", o.err, o.diagnostics)
		}
		apiError(w, 502, err)
		return
	}
	events.emit(harnessTestPassed, where{}, "The test of the harness "+name+" worked", fields{"harness": name, "duration_ms": time.Since(start).Milliseconds()})
	respond(w, map[string]any{"harness": name, "result": o.answer, "latency_ms": time.Since(start).Milliseconds()})
}

// testModelAPI asks the report model for a short answer, for the Test button.
func testModelAPI(w http.ResponseWriter, r *http.Request, s *settings) {
	start := time.Now()
	out, err := testModel(r.Context(), s)
	model := s.str("report", "model")
	if err != nil {
		if r.Context().Err() == nil { // Not when the browser went away.
			failed := fields{"model": model, "duration_ms": time.Since(start).Milliseconds(), "err": err}
			var answer *modelError
			if errors.As(err, &answer) {
				failed["status"] = answer.Status
			}
			events.emit(modelTestFailed, where{}, "The test of the model "+model+" failed: "+err.Error(), failed)
		}
		apiError(w, 502, err)
		return
	}
	events.emit(modelTestPassed, where{}, "The test of the model "+model+" worked", fields{"model": model, "duration_ms": time.Since(start).Milliseconds()})
	respond(w, map[string]any{"result": out, "model": model, "latency_ms": time.Since(start).Milliseconds()})
}

// testHarness runs the harness once with a short prompt and returns all it did.
func testHarness(ctx context.Context, s *settings) outcome {
	args, err := commandArgs(s, prompt{Body: "Reply with exactly NIGHTAGENT_OK."}, "")
	if err != nil {
		return outcome{err: err, code: -1}
	}
	ctx, cancel := context.WithTimeout(ctx, min(s.duration("harness", "timeout"), 45*time.Second))
	defer cancel()
	return execute(ctx, args, s.path(s.str("harness", "workdir")), os.Environ(), func(string) {}, func(string) {})
}
func testModel(ctx context.Context, s *settings) (string, error) {
	model := newReportModel(s)
	defer model.client.CloseIdleConnections()
	return model.ask(ctx, "test", "Reply with exactly NIGHTAGENT_OK.")
}
