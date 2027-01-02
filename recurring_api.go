package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
	maxPreviewDates = 5
)

var entityTagPattern = regexp.MustCompile(`^"([^",]+)"$`)

type scheduleHandler func(w http.ResponseWriter, req *http.Request, id string) (any, error)

// scheduleAPI serves /api/schedules.
func (e *engine) scheduleAPI(w http.ResponseWriter, req *http.Request, parts []string) {
	e.mu.Lock()
	r := e.recurring
	e.mu.Unlock()
	if r == nil {
		respondError(w, req, errNotRunning())
		return
	}
	methods, id := r.routes(parts)
	if methods == nil {
		respondError(w, req, notFound())
		return
	}
	if id != "" && !validScheduleID(id) {
		respondError(w, req, newScheduleError(http.StatusBadRequest, "invalid_request", "Invalid schedule ID."))
		return
	}
	handler := methods[req.Method]
	if handler == nil {
		for method := range methods {
			w.Header().Add("Allow", method)
		}
		respondError(w, req, newScheduleError(http.StatusMethodNotAllowed, "method_not_allowed", "This method is not allowed here."))
		return
	}
	value, err := handler(w, req, id)
	if err != nil {
		respondError(w, req, err)
		return
	}
	if req.Method == http.MethodPost && len(parts) == 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
	}
	respond(w, value)
}

func (r *recurring) routes(parts []string) (map[string]scheduleHandler, string) {
	switch {
	case len(parts) == 0:
		return map[string]scheduleHandler{"GET": r.handleList, "POST": r.handleCreate}, ""
	case len(parts) == 1 && parts[0] == "preview":
		return map[string]scheduleHandler{"POST": r.handlePreview}, ""
	case len(parts) == 1:
		return map[string]scheduleHandler{"GET": r.handleRead, "PUT": r.handleReplace}, parts[0]
	case len(parts) == 2 && parts[1] == "status":
		return map[string]scheduleHandler{"GET": r.handleStatus}, parts[0]
	case len(parts) == 2 && parts[1] == "runs":
		return map[string]scheduleHandler{"GET": r.handleHistory}, parts[0]
	case len(parts) == 2 && parts[1] == "recalculate":
		return map[string]scheduleHandler{"POST": r.handleRecalculate}, parts[0]
	}
	return nil, ""
}

// respondError writes a scheduleError. Any other error is hidden from the
// browser and written to the log as request.failed.
func respondError(w http.ResponseWriter, req *http.Request, err error) {
	var issue *scheduleError
	if !errors.As(err, &issue) {
		failedRequest(req, http.StatusInternalServerError, err)
		issue = newScheduleError(http.StatusInternalServerError, "internal_error", "The request failed. See the service log.")
	}
	if issue.Status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "2")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(issue.Status)
	json.NewEncoder(w).Encode(issue)
}

func errNotRunning() *scheduleError {
	return newScheduleError(http.StatusServiceUnavailable, "runtime_unavailable", "Schedules could not start. Check the service log, then restart NightAgent.")
}

func notFound() *scheduleError {
	return newScheduleError(http.StatusNotFound, "not_found", "This schedule does not exist.")
}

func invalidRequest(message string) *scheduleError {
	return newScheduleError(http.StatusBadRequest, "invalid_request", message)
}

func readScheduleBody(w http.ResponseWriter, req *http.Request, value any) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxRequestBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The request is too large.")
	}
	if err != nil {
		return invalidRequest("The request could not be read.")
	}
	if !utf8.Valid(body) {
		return invalidRequest("The request must be UTF-8 text.")
	}
	if err = strictJSON(body, value); err != nil {
		return invalidRequest("Invalid request: " + err.Error())
	}
	return nil
}

// scheduleInput is the body of create and replace requests.
type scheduleInput struct {
	ID       string          `json:"id"`
	Prompt   *string         `json:"prompt"`
	Settings json.RawMessage `json:"settings"`
	Script   *string         `json:"script"`
}

func (i scheduleInput) definition() (definition, error) {
	files := scheduleFiles{Prompt: optionalBytes(i.Prompt), Settings: i.Settings, Script: optionalBytes(i.Script)}
	d := parseDefinition(i.ID, files)
	if d.Issue != nil {
		return d, d.Issue
	}
	if !validScheduleID(i.ID) {
		err := invalidRequest("Use 1 to 63 lowercase letters, digits and dashes for the ID. Some names are reserved.")
		return d, err.at("id")
	}
	raw, err := d.Settings.encode()
	if err != nil {
		return d, err
	}
	return d.withSettings(raw), nil
}

// encode writes settings.json in the format that every save uses.
func (s scheduleSettings) encode() ([]byte, error) {
	b, err := json.MarshalIndent(s, "", "  ")
	return append(b, '\n'), err
}

// withSettings returns a copy that stores its settings as the given bytes.
func (d definition) withSettings(raw []byte) definition {
	d.Files.Settings = raw
	d.Revision = scheduleRevision(d.ID, d.Files)
	return d
}

func optionalBytes(text *string) []byte {
	if text == nil {
		return nil
	}
	return []byte(*text)
}

func (r *recurring) handleCreate(w http.ResponseWriter, req *http.Request, _ string) (any, error) {
	var input scheduleInput
	if err := readScheduleBody(w, req, &input); err != nil {
		return nil, err
	}
	d, err := r.save(req.Context(), input, "")
	if err != nil {
		return nil, err
	}
	r.e.mu.Lock()
	w.Header().Set("Location", r.e.s.str("server", "base_path")+"/api/schedules/"+d.ID)
	r.e.mu.Unlock()
	return definitionView(w, d), nil
}

func (r *recurring) handleReplace(w http.ResponseWriter, req *http.Request, id string) (any, error) {
	previous, err := requiredTag(req)
	if err != nil {
		return nil, err
	}
	var input scheduleInput
	if err = readScheduleBody(w, req, &input); err != nil {
		return nil, err
	}
	if input.ID != id {
		return nil, newScheduleError(http.StatusConflict, "id_mismatch", "The ID in the body does not match the address.")
	}
	d, err := r.save(req.Context(), input, previous)
	if err != nil {
		return nil, err
	}
	return definitionView(w, d), nil
}

// requiredTag reads the revision from If-Match.
func requiredTag(req *http.Request) (string, error) {
	tags := req.Header.Values("If-Match")
	if len(tags) == 0 {
		return "", newScheduleError(http.StatusPreconditionRequired, "precondition_required", "Send the ETag of the version you edited in If-Match.")
	}
	match := entityTagPattern.FindStringSubmatch(tags[0])
	if len(tags) != 1 || match == nil {
		return "", invalidRequest("If-Match must be one ETag exactly as it was received.")
	}
	return match[1], nil
}

// scheduleSaveLooked is a test hook: a save has looked at its project and has
// not taken the lock of the files yet to publish.
var scheduleSaveLooked = func() {}

// save validates and publishes a definition. previous is the revision being
// replaced, or empty to create. It returns once the files and cursor are durable.
func (r *recurring) save(ctx context.Context, input scheduleInput, previous string) (definition, error) {
	now := time.Now()
	d, err := input.definition()
	if err != nil {
		noteCalculation(d, "save", time.Time{}, err, 0, true) // A rule that never gives a date.
		return d, err
	}
	r.e.mu.Lock()
	usable := r.e.projectsUsable(d.Options)
	r.e.mu.Unlock()
	current, err := r.replaceable(d.ID, previous)
	if err != nil {
		return d, err
	}
	if current.Issue == nil && reflect.DeepEqual(d.Settings, current.Settings) {
		d = d.withSettings(current.Files.Settings) // Keep the user's own formatting.
	}
	if d.Revision == current.Revision {
		return current, nil
	}
	started := time.Now()
	first, err := r.scripts.firstDate(ctx, d, current, r.scriptsEnabled(), now)
	took := time.Since(started)
	if err != nil {
		noteCalculation(d, "save", first, err, took, true)
		return d, err
	}
	used := false // Whether the first date is stored with the save.
	if !first.IsZero() {
		defer func() { noteCalculation(d, "save", first, nil, took, used) }()
	}
	scheduleSaveLooked()
	r.files.Lock()
	defer r.files.Unlock()
	if _, err = r.checkReplaceable(d.ID, previous); err != nil { // It may have changed meanwhile.
		return d, err
	}
	// The removal of a project takes r.files before it looks at the schedules, so
	// none can go between this look and the files.
	r.e.mu.Lock()
	err = r.e.projectsGone(usable)
	r.e.mu.Unlock()
	if err != nil {
		return d, err
	}
	if err = publishDefinition(r.root, d.ID, d.Files, previous); err != nil {
		return d, storageError(d.ID, err)
	}
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	item := r.item(d.ID)
	r.accept(item, d, now)
	if used = !first.IsZero() && !item.record.Pending.IsZero() && first.After(item.record.Pending); used {
		r.update(item, item.record.calculated(first, nil))
	}
	r.notify()
	r.e.notify()
	if item.unsaved {
		return d, r.outage
	}
	return d, nil
}

// storageError keeps a typed error and hides the details of any other one,
// which go to the log as schedule.save_failed.
func storageError(id string, err error) error {
	var issue *scheduleError
	if errors.As(err, &issue) {
		return issue
	}
	events.emit(scheduleSaveFailed, where{Schedule: id}, "The schedule "+id+" could not be saved: "+err.Error(), fields{"err": err})
	issue = newScheduleError(http.StatusServiceUnavailable, "storage_unavailable", "The schedule could not be saved. Load it again to see what was stored.")
	issue.Retryable = true
	return issue
}

// replaceable reads the folder that a save would replace and checks that the
// save is allowed. Creating needs a free ID.
func (r *recurring) replaceable(id, previous string) (definition, error) {
	r.files.Lock()
	defer r.files.Unlock()
	return r.checkReplaceable(id, previous)
}

// refusedFor is 503 when the folder is not the opened one, or when the schedule is
// missing and a write would overwrite what NightAgent knows of it. It looks at the
// disk, so the caller does not hold e.mu.
func (r *recurring) refusedFor(id string) error {
	if !r.opened() {
		return errSchedulesElsewhere()
	}
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	if item := r.items[id]; item != nil && item.missing {
		return errSchedulesAway()
	}
	return nil
}

func (r *recurring) checkReplaceable(id, previous string) (definition, error) {
	if err := r.refusedFor(id); err != nil {
		return definition{}, err
	}
	if previous == "" {
		_, err := os.Lstat(filepath.Join(r.root, id))
		if errors.Is(err, fs.ErrNotExist) {
			return definition{}, nil
		}
		if err != nil {
			return definition{}, err
		}
		return definition{}, errIDExists()
	}
	current, err := readDefinition(r.root, id)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return current, notFound()
	case err != nil:
		return current, err
	case current.Revision != previous:
		return current, errRevisionChanged()
	case current.Protected != "":
		code := "unsafe_definition"
		if current.Issue != nil {
			code = current.Issue.Code
		}
		return current, newScheduleError(http.StatusConflict, code, current.Protected)
	}
	return current, nil
}

func (r *recurring) scriptsEnabled() bool {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	return r.e.s.flag("recurring", "scripts_enabled")
}

func errScriptsDisabled() *scheduleError {
	return newScheduleError(http.StatusForbidden, "scripts_disabled", "JavaScript schedules are turned off. Set recurring.scripts_enabled in the host configuration and restart.")
}

func (r *recurring) handleRead(w http.ResponseWriter, _ *http.Request, id string) (any, error) {
	r.files.Lock()
	refused := r.refusedFor(id)
	var d definition
	var err error
	if refused == nil {
		d, err = readDefinition(r.root, id)
	}
	r.files.Unlock()
	if refused != nil {
		return nil, refused
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, notFound()
	}
	if err != nil {
		return nil, err
	}
	return definitionView(w, d), nil
}

// definitionView is the editable form of a definition, sent with its ETag. A
// broken definition also explains what to repair.
func definitionView(w http.ResponseWriter, d definition) map[string]any {
	w.Header().Set("ETag", `"`+d.Revision+`"`)
	view := map[string]any{"id": d.ID, "prompt": textOrNil(d.Files.Prompt), "settings": nil}
	if d.Files.Script != nil {
		view["script"] = textOrNil(d.Files.Script)
	}
	if d.Settings.Version != 0 {
		view["settings"] = d.Settings
	} else {
		view["raw_settings"] = textOrNil(d.Files.Settings)
	}
	if d.Issue != nil {
		view["issues"] = []*scheduleError{d.Issue}
	}
	if d.Protected != "" {
		view["protected"] = d.Protected
	}
	return view
}

// textOrNil never echoes binary or truncated content.
func textOrNil(b []byte) any {
	if b == nil || !utf8.Valid(b) || len(b) > maxScheduleFileBytes {
		return nil
	}
	return string(b)
}

func (r *recurring) handleRecalculate(w http.ResponseWriter, req *http.Request, id string) (any, error) {
	revision, err := requiredTag(req)
	if err != nil {
		return nil, err
	}
	if err = readScheduleBody(w, req, &struct{}{}); err != nil {
		return nil, err
	}
	r.files.Lock()
	opened := r.opened()
	r.files.Unlock()
	if !opened {
		return nil, errSchedulesElsewhere()
	}
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	item := r.visible(id)
	switch {
	case item == nil:
		return nil, notFound()
	case item.missing:
		return nil, errSchedulesAway()
	case item.held || item.definition.Revision != revision:
		return nil, errRevisionChanged()
	case item.record.Issue == nil || !r.armed(item.definition):
		return nil, newScheduleError(http.StatusConflict, "not_blocked", "Only an enabled schedule whose last calculation failed can be recalculated.")
	}
	now := time.Now()
	events.emit(scheduleChanged, where{Schedule: id}, "The schedule "+id+" is calculated again", fields{"change": "recalculated", "revision": item.definition.Revision, "type": item.definition.Settings.Schedule.Type})
	r.update(item, item.record.recalculate(now))
	r.notify()
	return r.view(item, r.latestRuns(), now), nil
}

type previewInput struct {
	Timezone string       `json:"timezone"`
	Schedule scheduleRule `json:"schedule"`
	Script   *string      `json:"script"`
	After    string       `json:"after"`
	Count    *int         `json:"count"`
}

type previewDate struct {
	At    time.Time `json:"at"`
	Local string    `json:"local"`
}

type previewWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Index   int    `json:"index,omitempty"`
}

func (r *recurring) handlePreview(w http.ResponseWriter, req *http.Request, _ string) (any, error) {
	var input previewInput
	if err := readScheduleBody(w, req, &input); err != nil {
		return nil, err
	}
	count := maxPreviewDates
	if input.Count != nil {
		count = *input.Count
	}
	if count < 1 || count > maxPreviewDates {
		return nil, invalidRequest(fmt.Sprintf("count must be between 1 and %d.", maxPreviewDates)).at("count")
	}
	after := time.Now().UTC().Truncate(time.Millisecond)
	if input.After != "" {
		var err error
		if after, err = parseInstant(input.After); err != nil {
			return nil, invalidRequest("after: " + err.Error() + ".").at("after")
		}
	}
	rule, issue := newTimeRule(input.Schedule, input.Timezone)
	if issue == nil {
		issue = checkScriptPresence(input.Schedule.Type, optionalBytes(input.Script))
	}
	if issue != nil {
		return nil, issue
	}
	if input.Schedule.Type == "script" && !r.scriptsEnabled() {
		return nil, errScriptsDisabled()
	}
	d := definition{Settings: scheduleSettings{Timezone: input.Timezone, Schedule: input.Schedule}, Files: scheduleFiles{Script: optionalBytes(input.Script)}}
	dates, at := []previewDate{}, after
	for i := 1; i <= count; i++ {
		next, err := r.scripts.nextFor(req.Context(), r.scripts.preview, d, at)
		if errors.As(err, &issue) {
			failed := *issue
			failed.Message = fmt.Sprintf("Occurrence %d: %s", i, issue.Message)
			return nil, &failed
		}
		if err != nil {
			return nil, err
		}
		dates = append(dates, previewDate{At: next, Local: localInstant(next, input.Timezone)})
		at = next
	}
	r.e.mu.Lock()
	s := r.e.s
	r.e.mu.Unlock()
	return map[string]any{"after": after, "timezone": input.Timezone, "occurrences": dates, "warnings": previewWarnings(s, input.Schedule.Type, rule, dates)}, nil
}

func previewWarnings(s *settings, ruleType string, rule timeRule, dates []previewDate) []previewWarning {
	warnings := []previewWarning{}
	warn := func(index int, code, message string) {
		warnings = append(warnings, previewWarning{Code: code, Message: message, Index: index})
	}
	if !s.flag("recurring", "enabled") {
		warn(0, "scheduling_disabled", "Automatic scheduling is off, so saved prompts wait until it is turned on.")
	}
	if ruleType == "script" {
		warn(0, "punctual_start_assumed", "These dates assume every run starts on time. A late run can change the dates after it.")
	}
	if interval, ok := rule.(intervalRule); ok && interval.every < time.Minute.Milliseconds() {
		warn(0, "high_frequency", fmt.Sprintf("This can start up to %d runs a day.", 24*time.Hour.Milliseconds()/interval.every))
	}
	calendar, isCalendar := rule.(calendarRule)
	stops := "This is the minute schedule.stop_after closes the window, so the run would not start any work."
	if s.advanced() {
		// The run of the closing minute itself gets the next hours (stopAhead).
		stops = "The working hours close less than a minute after this, so the run would start hardly any work."
	}
	for i, date := range dates {
		if isCalendar && calendar.shifted(date.At) {
			warn(i+1, "clock_change", "The clock skips the chosen time on this date, so the run moves to the next valid minute.")
		}
		for _, limit := range []struct {
			closes  time.Time
			message string
		}{
			{s.stopAhead(date.At, true), stops},
			{s.deadline(date.At, s.str("budget", "cutoff")), "This is the minute budget.cutoff ends retries, so a usage limit would fail the run."},
		} {
			if !limit.closes.IsZero() && limit.closes.Sub(date.At) < time.Minute {
				warn(i+1, "window_closing", limit.message)
			}
		}
	}
	return warnings
}

// page returns the items after the cursor, which holds the key of the last item
// already sent. It asks the client to start over if that item moved or is gone.
func page[T any](items []T, key func(T) string, query url.Values) ([]T, *string, error) {
	limit, err := pageSize(query.Get("limit"), defaultPageSize)
	if err != nil {
		return nil, nil, err
	}
	start := 0
	if cursor := query.Get("cursor"); cursor != "" {
		last, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return nil, nil, invalidRequest("Invalid cursor.")
		}
		for start < len(items) && key(items[start]) != string(last) {
			start++
		}
		if start == len(items) {
			return nil, nil, newScheduleError(http.StatusConflict, "list_changed", "The list changed. Load it again from the start.")
		}
		start++
	}
	end := min(start+limit, len(items))
	selected := append([]T{}, items[start:end]...)
	if end == len(items) {
		return selected, nil, nil
	}
	next := base64.RawURLEncoding.EncodeToString([]byte(key(items[end-1])))
	return selected, &next, nil
}

func pageSize(value string, fallback int) (int, error) {
	if value == "" {
		return fallback, nil
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 1 || limit > maxPageSize {
		return 0, invalidRequest(fmt.Sprintf("limit must be between 1 and %d.", maxPageSize))
	}
	return limit, nil
}

// recentRuns returns the newest runs plus any older one that is still active.
// Without a limit it returns every run, as it always has.
func (e *engine) recentRuns(value string) ([]*run, error) {
	limit, err := pageSize(value, len(e.runs))
	if err != nil {
		return nil, err
	}
	runs := []*run{}
	for i, r := range e.runs {
		if i < limit || r.Finished.IsZero() {
			runs = append(runs, r)
		}
	}
	return runs, nil
}

func optionalTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	utc := t.UTC()
	return &utc
}

func matchesText(search string, values ...string) bool {
	for _, value := range values {
		if strings.Contains(strings.ToLower(value), strings.ToLower(search)) {
			return true
		}
	}
	return false
}
