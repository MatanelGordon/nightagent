package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The Logs page's part of the API, below api/logs (specification, section 11).
// It reads and checks every parameter, holds the limit of four long requests,
// and hands the rest to the reader (logsread.go, logsdownload.go) and the chat
// (logschat.go). It is routed before api(), which holds the engine lock for a
// whole request, because reading logs takes time: here the lock is held only to
// look up a run or a step.

const (
	logsMaxRows    = 200000    // one load at most, section 13
	logsMaxBytes   = 100 << 20 // of text
	logsSlots      = 4         // range, download and ZIP requests at once
	logsRawMax     = 262144    // characters of one raw request
	logsRawLength  = 6000      // a part of the details, when the page names no length
	logsFlushBytes = 64 << 10  // a range is sent on in parts of about this size
)

// logsBusy holds one place for each range, download or ZIP request that runs.
var logsBusy = make(chan struct{}, logsSlots)

// logsHealth says how the log is. Tests hand in their own.
var logsHealth = func() logHealth { return events.health() }

// logsParameters are the parameters of each path below api/logs that takes GET.
// api/logs/chat takes POST, and its parameters are in the body.
var logsParameters = map[string][]string{
	"":         nil,
	"events":   nil,
	"size":     {"from", "to", "app", "step", "steps"},
	"range":    {"from", "to", "app", "step", "steps", "after", "max_rows", "max_bytes"},
	"download": {"from", "to", "app", "step", "steps", "format", "run"},
	"raw":      {"ref", "view", "offset", "length", "download"},
}

// logsTimeLayouts are times without a zone, which mean NightAgent's timezone.
var logsTimeLayouts = []string{"2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02T15:04:05.999999999"}

// logsChatKinds are the calls that api/logs/chat passes on.
var logsChatKinds = []string{"action", "notes", "answer"}

// logsBadInput is a mistake in what the browser sent: 400. It begins with the
// name of the parameter.
type logsBadInput string

func (b logsBadInput) Error() string { return string(b) }

func logsMistake(format string, a ...any) error { return logsBadInput(fmt.Sprintf(format, a...)) }

// logsAPI answers api/logs and every path below it. parts are the path below api/logs.
func (e *engine) logsAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	w.Header().Set("Cache-Control", "no-store")
	name := strings.Join(parts, "/")
	if name == "chat" {
		e.logsChat(w, r)
		return
	}
	allowed, known := logsParameters[name]
	if !known {
		apiError(w, http.StatusNotFound, errors.New("log endpoint not found"))
		return
	}
	if r.Method != "GET" {
		w.Header().Set("Allow", "GET")
		apiError(w, http.StatusMethodNotAllowed, fmt.Errorf("method %s: this address of the log answers GET", r.Method))
		return
	}
	values, err := logsValues(r.URL.RawQuery, name, allowed)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	switch name {
	case "":
		respond(w, logsInfo(s))
	case "events":
		respond(w, map[string]any{"events": logsEvents()})
	case "raw":
		e.logsRaw(w, r, values)
	default:
		e.logsRead(w, r, values, s, name)
	}
}

// logsValues reads the parameters and refuses those that the path does not take.
func logsValues(query, path string, allowed []string) (url.Values, error) {
	values, err := url.ParseQuery(query)
	if err != nil {
		return nil, logsMistake("address has a parameter that cannot be read: %v", err)
	}
	for key := range values {
		if !logsContains(allowed, key) {
			return nil, logsMistake("%s is not a parameter of api/logs/%s", key, path)
		}
	}
	return values, nil
}

func logsContains(list []string, word string) bool {
	for _, item := range list {
		if item == word {
			return true
		}
	}
	return false
}

// logsOne is a parameter that may be given once, or "".
func logsOne(values url.Values, name string) (string, error) {
	switch list := values[name]; len(list) {
	case 0:
		return "", nil
	case 1:
		return list[0], nil
	}
	return "", logsMistake("%s is given more than once", name)
}

// logsRead answers size, range and download, which read a range.
func (e *engine) logsRead(w http.ResponseWriter, r *http.Request, values url.Values, s *settings, name string) {
	q, err := e.logsQuery(values, s, name)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	if name == "size" {
		size, err := e.logSize(q)
		if err != nil {
			logsFailed(w, r, err)
			return
		}
		respond(w, size)
		return
	}
	if !logsTake(w) {
		return
	}
	defer func() { <-logsBusy }()
	if name == "download" {
		e.logDownload(w, r, q)
		return
	}
	logsStreamRange(w, r, q, e.logRange)
}

// logsTake holds a place of the four, or answers 429.
func logsTake(w http.ResponseWriter) bool {
	select {
	case logsBusy <- struct{}{}:
		return true
	default:
		apiError(w, http.StatusTooManyRequests, fmt.Errorf("more than %d range, download or ZIP requests at once. Try again when one has ended", logsSlots))
		return false
	}
}

// logsFailed answers an error of the reader: 400 for a mistake, 404 for a file
// that is gone, and 500 for the rest, which is also a request.failed.
func logsFailed(w http.ResponseWriter, r *http.Request, err error) {
	var mistake logsBadInput
	switch {
	case errors.As(err, &mistake):
		apiError(w, http.StatusBadRequest, err)
	case errors.Is(err, errLogGone):
		apiError(w, http.StatusNotFound, err)
	default:
		events.emit(requestFailed, where{}, "A request of the Logs page failed: "+err.Error(),
			fields{"method": r.Method, "path": r.URL.Path, "status": http.StatusInternalServerError, "err": err})
		apiError(w, http.StatusInternalServerError, err)
	}
}

// logsQuery reads the range and its sources. path is size, range or download.
func (e *engine) logsQuery(values url.Values, s *settings, path string) (logQuery, error) {
	q := logQuery{MaxRows: logsMaxRows, MaxBytes: logsMaxBytes}
	if path == "download" {
		q.MaxRows, q.MaxBytes = 0, 0
		if _, zip := values["run"]; zip {
			return e.logsRunQuery(values, q)
		}
		format, err := logsOne(values, "format")
		if err != nil || format != "jsonl" && format != "text" {
			return q, logsMistake("format must be jsonl or text")
		}
		q.Format = format
	}
	if err := logsBounds(values, s, &q); err != nil {
		return q, err
	}
	if err := e.logsSources(values, &q); err != nil {
		return q, err
	}
	if path != "range" {
		return q, nil
	}
	rows, err := logsLimit(values, "max_rows", logsMaxRows)
	if err != nil {
		return q, err
	}
	size, err := logsLimit(values, "max_bytes", logsMaxBytes)
	if err != nil {
		return q, err
	}
	if rows > 0 {
		q.MaxRows = int(rows)
	}
	if size > 0 {
		q.MaxBytes = size
	}
	return q, e.logsAfter(values, &q)
}

// logsLimit reads max_rows or max_bytes, which lower a limit to what the page
// has left. It is 0 when the page names none.
func logsLimit(values url.Values, name string, most int64) (int64, error) {
	text, err := logsOne(values, name)
	if err != nil || text == "" {
		return 0, err
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n < 1 || n > most {
		return 0, logsMistake("%s must be a number from 1 to %d", name, most)
	}
	return n, nil
}

// logsRunQuery is the download of one run as ZIP, which takes run alone.
func (e *engine) logsRunQuery(values url.Values, q logQuery) (logQuery, error) {
	run, err := logsOne(values, "run")
	if err != nil {
		return q, err
	}
	if len(values) > 1 {
		return q, logsMistake("run is the ZIP of one run and takes no other parameter")
	}
	if !e.logsKnown(run, "") {
		return q, logsMistake("run %q is not a run of this NightAgent", run)
	}
	q.Run = run
	return q, nil
}

// logsBounds reads from and to.
func logsBounds(values url.Values, s *settings, q *logQuery) error {
	for _, name := range []string{"from", "to"} {
		text, err := logsOne(values, name)
		if err != nil {
			return err
		}
		if text == "" {
			if name == "from" {
				return logsMistake("from is required, such as 2026-12-18T17:00")
			}
			continue
		}
		at, ok := logsTime(text, s.zone)
		if !ok {
			return logsMistake("%s must be a time such as 2026-12-18T17:00 in %s, or RFC 3339 such as 2026-12-18T15:00:00Z", name, s.zone)
		}
		if name == "from" {
			q.From = at
		} else {
			q.To = at
		}
	}
	if !q.To.IsZero() && !q.To.After(q.From) {
		return logsMistake("to must be later than from")
	}
	return nil
}

// logsTime reads a time in RFC 3339, or without a zone in NightAgent's timezone.
// A time that the clock shows twice in autumn is the first one, as the schedule
// reads it.
func logsTime(text string, zone *time.Location) (time.Time, bool) {
	if at, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return at, true
	}
	for _, layout := range logsTimeLayouts {
		at, err := time.ParseInLocation(layout, text, zone)
		if err != nil {
			continue
		}
		wall := at.Format("2006-01-02T15:04:05.999999999")
		for _, shift := range []time.Duration{time.Hour, 30 * time.Minute} {
			if earlier := at.Add(-shift); earlier.Format("2006-01-02T15:04:05.999999999") == wall {
				return earlier, true
			}
		}
		return at, true
	}
	return time.Time{}, false
}

// logsSources reads app, step and steps. A step is only one of a known run.
func (e *engine) logsSources(values url.Values, q *logQuery) error {
	app, err := logsOne(values, "app")
	if err != nil || app != "" && app != "0" && app != "1" {
		return logsMistake("app must be 1 for NightAgent's own records, or 0")
	}
	steps, err := logsOne(values, "steps")
	if err != nil || steps != "" && steps != "all" {
		return logsMistake("steps must be all, for every session in the range")
	}
	q.App, q.AllSteps = app == "1", steps == "all"
	for _, name := range values["step"] {
		run, step, _ := strings.Cut(name, "/")
		if step == "" || !e.logsKnown(run, step) {
			return logsMistake("step %q is not <run>/<step> of a known run", name)
		}
		q.Steps = append(q.Steps, where{Run: run, Step: step})
	}
	if !q.App && !q.AllSteps && len(q.Steps) == 0 {
		return logsMistake("source is missing: give app=1, step=<run>/<step> or steps=all")
	}
	return nil
}

// logsAfter reads the rows behind which the sources go on. Each is of a source of the range.
func (e *engine) logsAfter(values url.Values, q *logQuery) error {
	for _, text := range values["after"] {
		ref, err := parseLogRef(text)
		if err != nil {
			return logsMistake("after %v", err)
		}
		chosen := ref.App() && q.App || !ref.App() && (q.AllSteps || logsChosen(q.Steps, ref))
		if !ref.App() && !e.logsKnown(ref.Run, ref.Step) || !chosen {
			return logsMistake("after %q names a source that is not in the range", text)
		}
		q.After = append(q.After, ref)
	}
	return nil
}

func logsChosen(steps []where, ref logRef) bool {
	for _, step := range steps {
		if step.Run == ref.Run && step.Step == ref.Step {
			return true
		}
	}
	return false
}

// logsKnown reports whether the run is known, and with a step, whether it has that step.
func (e *engine) logsKnown(run, step string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(run)
	return r != nil && (step == "" || r.getStep(step) != nil)
}

// logRef is where the original line of a row is: a:<file>:<offset> for a record,
// s:<run>/<step>:<offset>:<part> for a session row. File is the time in the name
// of a log file, such as 20261218T170000.123Z or 20261218T170000.123Z-2.
type logRef struct {
	File      string
	Run, Step string
	Offset    int64
	Part      int
}

var logRefFile = regexp.MustCompile(`^\d{8}T\d{6}\.\d{3}Z(-[1-9]\d{0,5})?$`)

// App reports whether the ref is of NightAgent's own records.
func (r logRef) App() bool { return r.File != "" }

func (r logRef) String() string {
	if r.App() {
		return fmt.Sprintf("a:%s:%d", r.File, r.Offset)
	}
	return fmt.Sprintf("s:%s/%s:%d:%d", r.Run, r.Step, r.Offset, r.Part)
}

// parseLogRef reads a ref. It does not say whether its run or file exists.
func parseLogRef(text string) (logRef, error) {
	wrong := fmt.Errorf("%q is not a:<file>:<offset> or s:<run>/<step>:<offset>:<part>", text)
	kind, rest, _ := strings.Cut(text, ":")
	parts := strings.Split(rest, ":")
	number := func(word string) (int64, bool) {
		n, err := strconv.ParseInt(word, 10, 64)
		return n, err == nil && n >= 0 && word == strconv.FormatInt(n, 10)
	}
	switch {
	case kind == "a" && len(parts) == 2 && logRefFile.MatchString(parts[0]):
		offset, ok := number(parts[1])
		if ok {
			return logRef{File: parts[0], Offset: offset}, nil
		}
	case kind == "s" && len(parts) >= 3:
		offset, okOffset := number(parts[len(parts)-2])
		part, okPart := number(parts[len(parts)-1])
		run, step, cut := strings.Cut(strings.Join(parts[:len(parts)-2], ":"), "/")
		if okOffset && okPart && cut && safeName(run) && safeName(step) {
			return logRef{Run: run, Step: step, Offset: offset, Part: int(part)}, nil
		}
	}
	return logRef{}, wrong
}

// logsReader is the reader of a range, e.logRange.
type logsReader func(ctx context.Context, q logQuery, each func(logRow) error) (logEnd, error)

// logsStreamRange sends the range as JSON lines: the state, the rows and the end.
// A stream without its end was cut off, and the page goes on behind its last rows.
func logsStreamRange(w http.ResponseWriter, r *http.Request, q logQuery, read logsReader) {
	out := &logsStream{w: w}
	end, err := read(r.Context(), q, out.row)
	if err == nil {
		err = out.line(end)
	}
	if err != nil && !out.sent {
		logsFailed(w, r, err)
		return
	}
	out.flush()
}

// logsStream collects the lines of a range and sends them on in parts.
type logsStream struct {
	w    http.ResponseWriter
	buf  bytes.Buffer
	sent bool // the answer has begun, so an error can only end it
}

func (o *logsStream) row(row logRow) error { return o.line(row) }

func (o *logsStream) line(value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	o.buf.Write(b)
	o.buf.WriteByte('\n')
	if o.buf.Len() < logsFlushBytes {
		return nil
	}
	return o.flush()
}

func (o *logsStream) flush() error {
	if !o.sent {
		o.w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		o.sent = true
	}
	_, err := o.w.Write(o.buf.Bytes())
	o.buf.Reset()
	if flusher, ok := o.w.(http.Flusher); ok && err == nil {
		flusher.Flush()
	}
	return err
}

// logsRawAsk is what api/logs/raw was asked for.
type logsRawAsk struct {
	ref, view      string
	offset, length int
	download       bool
}

// logsTexts is the reader of a row's full text, e.logRaw.
type logsTexts func(ref, view string, offset, length int) (logText, error)

func (e *engine) logsRaw(w http.ResponseWriter, r *http.Request, values url.Values) {
	ask, err := e.logsRawQuery(values)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	logsRawAnswer(w, r, ask, e.logRaw)
}

// logsRawAnswer answers a part of the full text of a row or of its original
// line, or with download=1 all of it as a file.
func logsRawAnswer(w http.ResponseWriter, r *http.Request, ask logsRawAsk, read logsTexts) {
	if !ask.download {
		text, err := read(ask.ref, ask.view, ask.offset, ask.length)
		if err != nil {
			logsFailed(w, r, err)
			return
		}
		respond(w, text)
		return
	}
	text, err := read(ask.ref, ask.view, 0, logsRawMax)
	if err != nil {
		logsFailed(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="nightagent-`+ask.view+`.txt"`)
	for {
		if _, err := io.WriteString(w, text.Text); err != nil || text.Next == 0 {
			return
		}
		if text, err = read(ask.ref, ask.view, text.Next, logsRawMax); err != nil {
			return // the answer has begun, so it ends short
		}
	}
}

func (e *engine) logsRawQuery(values url.Values) (logsRawAsk, error) {
	words := map[string]string{}
	for _, name := range logsParameters["raw"] {
		word, err := logsOne(values, name)
		if err != nil {
			return logsRawAsk{}, err
		}
		words[name] = word
	}
	ref, err := parseLogRef(words["ref"])
	if err != nil || !ref.App() && !e.logsKnown(ref.Run, ref.Step) {
		return logsRawAsk{}, logsMistake("ref %q is not a row of a known run or log file", words["ref"])
	}
	ask := logsRawAsk{ref: ref.String(), view: words["view"], length: logsRawLength, download: words["download"] == "1"}
	if ask.view == "" {
		ask.view = "text"
	}
	switch {
	case ask.view != "text" && ask.view != "line":
		return ask, logsMistake("view must be text or line")
	case words["offset"] != "" && !logsNumber(words["offset"], 0, math.MaxInt32, &ask.offset):
		return ask, logsMistake("offset must be a number of characters, 0 or more")
	case words["length"] != "" && !logsNumber(words["length"], 1, logsRawMax, &ask.length):
		return ask, logsMistake("length must be from 1 to %d characters", logsRawMax)
	case words["download"] != "" && !ask.download:
		return ask, logsMistake("download must be 1")
	}
	return ask, nil
}

func logsNumber(text string, low, high int, value *int) bool {
	n, err := strconv.Atoi(text)
	if err != nil || n < low || n > high {
		return false
	}
	*value = n
	return true
}

// logsChat checks the kind of a chat call and passes it on.
func (e *engine) logsChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		apiError(w, http.StatusMethodNotAllowed, fmt.Errorf("method %s: api/logs/chat answers POST", r.Method))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		apiError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("body is too large: %w", err))
		return
	}
	var call struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(body, &call); err != nil || !logsContains(logsChatKinds, call.Kind) {
		apiError(w, http.StatusBadRequest, logsMistake("kind must be action, notes or answer, in a JSON object"))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	e.logChat(w, r)
}

// logsInfoAnswer is GET api/logs.
type logsInfoAnswer struct {
	Now      string           `json:"now"`
	Timezone string           `json:"timezone"`
	Level    string           `json:"level"`
	Log      logsHealthAnswer `json:"log"`
	Chat     logChatInfo      `json:"chat"`
	Limits   map[string]int   `json:"limits"`
}

type logsHealthAnswer struct {
	Writable bool   `json:"writable"`
	Error    string `json:"error,omitempty"`  // why it cannot be written
	Since    string `json:"since,omitempty"`  // since when
	Oldest   string `json:"oldest,omitempty"` // the oldest record
	Newest   string `json:"newest,omitempty"` // the newest record
}

func logsInfo(s *settings) logsInfoAnswer {
	health := logsHealth()
	return logsInfoAnswer{
		Now: logsStamp(time.Now()), Timezone: s.str("schedule", "timezone"), Level: s.str("logs", "level"),
		Log:  logsHealthAnswer{Writable: health.Writable, Error: health.Error, Since: logsStamp(health.Since), Oldest: logsStamp(health.Oldest), Newest: logsStamp(health.Newest)},
		Chat: logChatStatus(s), Limits: map[string]int{"rows": logsMaxRows, "bytes": logsMaxBytes},
	}
}

// logsStamp is a time in UTC with milliseconds, or "" for none.
func logsStamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format("2006-01-02T15:04:05.000Z")
}

// logsEventAnswer is one event of GET api/logs/events.
type logsEventAnswer struct {
	Name    string            `json:"name"`
	Level   string            `json:"level"`
	Area    string            `json:"area"`
	Meaning string            `json:"meaning"`
	Hint    string            `json:"hint,omitempty"`
	Hints   map[string]string `json:"hints,omitempty"`
	Fields  []logsFieldAnswer `json:"fields"`
	Folds   bool              `json:"folds,omitempty"`
	Retired bool              `json:"retired,omitempty"`
}

type logsFieldAnswer struct {
	Name     string `json:"name"`
	Meaning  string `json:"meaning"`
	Optional bool   `json:"optional,omitempty"`
}

// logsEvents is the registry, then the events of session rows.
func logsEvents() []logsEventAnswer {
	answer := []logsEventAnswer{}
	for _, d := range append(append([]*eventDef{}, eventList...), sessionEvents...) {
		area, _, _ := strings.Cut(d.Name, ".")
		item := logsEventAnswer{Name: d.Name, Level: d.Level, Area: area, Meaning: d.Meaning, Hint: d.Hint, Hints: d.Hints, Fields: []logsFieldAnswer{}, Folds: d.Folds, Retired: d.Retired}
		for _, f := range d.Fields {
			item.Fields = append(item.Fields, logsFieldAnswer{Name: f.Name, Meaning: f.Meaning, Optional: f.Optional})
		}
		answer = append(answer, item)
	}
	return answer
}
