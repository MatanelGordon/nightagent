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
	"strconv"
	"time"
)

// The answers of api/logs that read the log: size, range, download and raw.
// logsapi.go has checked the path and the method; these hold the places of the
// long requests, send what the reader gives, and say what failed.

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
	defer func() {
		<-logsBusy
		logsPlaceReleased("long")
	}()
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
		logsPlaceTaken("long")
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
		events.emit(requestFailed, where{}, "A request of the Activity page failed: "+err.Error(),
			fields{"method": r.Method, "path": r.URL.Path, "status": http.StatusInternalServerError, "err": err})
		apiError(w, http.StatusInternalServerError, err)
	}
}

// logsFailedEarly answers an error before the first byte of the answer, unless
// the client went away, which is no failure of NightAgent and waits for no
// answer: the operator pressed Stop or chose a new range while it was read.
func logsFailedEarly(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return
	}
	logsFailed(w, r, err)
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
		logsFailedEarly(w, r, err)
		return
	}
	if sent := out.flush(); err == nil {
		err = sent
	}
	logsBroken(r, err, out.gone)
}

// logsBroken writes request.failed for an error after the answer began, which
// can then only end short: the browser sees no end line, and the log says why.
// A client that went away, so that writing to it failed, is none.
func logsBroken(r *http.Request, err, gone error) {
	if err == nil || gone != nil || r.Context().Err() != nil {
		return
	}
	failedRequest(r, http.StatusOK, err)
}

// logsWriteWait is how long one write of a long answer may wait for its
// client. A client that stopped reading then ends its request, and gives back
// its place of the four, or of raw.
var logsWriteWait = 30 * time.Second

var (
	logsPlaceTaken    = func(string) {}
	logsPlaceReleased = func(string) {}
)

// logsWriteSoon gives the next write of an answer logsWriteWait to finish.
func logsWriteSoon(w http.ResponseWriter) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(logsWriteWait)) // a writer without deadlines, as in a test, has none
}

// logsFlush sends on what was written so far.
func logsFlush(w http.ResponseWriter) {
	_ = http.NewResponseController(w).Flush() // a writer that cannot flush sends it at its end
}

// logsStream collects the lines of a range and sends them on in parts.
type logsStream struct {
	w    http.ResponseWriter
	buf  bytes.Buffer
	sent bool  // the answer has begun, so an error can only end it
	gone error // writing failed: the client went away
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
	logsWriteSoon(o.w)
	_, err := o.w.Write(o.buf.Bytes())
	o.buf.Reset()
	if err != nil {
		o.gone = err
		return err
	}
	logsFlush(o.w)
	return nil
}

// logsRawAsk is what api/logs/raw was asked for.
type logsRawAsk struct {
	ref, view      string
	offset, length int
	download       bool
}

// logsTexts is the reader of all of a row's full text, e.logRawText.
type logsTexts func(ref, view string) (string, error)

// logsRawPlaces bounds the raw requests that make a full text at once: each
// may read, decode and hide a line of 32 MB. A part waits for a place; the
// page reads one part after the other.
var logsRawPlaces = make(chan struct{}, logsSlots)

// logsRaw answers api/logs/raw. A download is one of the four long requests.
func (e *engine) logsRaw(w http.ResponseWriter, r *http.Request, values url.Values) {
	ask, err := e.logsRawQuery(values)
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return
	}
	if ask.download {
		if !logsTake(w) {
			return
		}
		defer func() {
			<-logsBusy
			logsPlaceReleased("long")
		}()
	}
	select {
	case logsRawPlaces <- struct{}{}:
		logsPlaceTaken("raw")
		defer func() {
			<-logsRawPlaces
			logsPlaceReleased("raw")
		}()
	case <-r.Context().Done():
		return // the client went away while it waited
	}
	logsRawAnswer(w, r, ask, e.logRawText)
}

// logsRawAnswer answers a part of the full text of a row or of its original
// line, or with download=1 all of it as a file.
// The text is read once, before the answer begins, so a file that fails or
// changes gives the status of its error and never a download that ends short.
func logsRawAnswer(w http.ResponseWriter, r *http.Request, ask logsRawAsk, read logsTexts) {
	text, err := read(ask.ref, ask.view)
	if err != nil {
		logsFailed(w, r, err)
		return
	}
	logsWriteSoon(w)
	if !ask.download {
		respond(w, logRawPart(text, ask.offset, ask.length))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="nightagent-`+ask.view+`.txt"`)
	for len(text) > 0 { // in parts, each with its own time to be read
		part := text[:min(len(text), logsFlushBytes)]
		if _, err := io.WriteString(w, part); err != nil {
			return // a client that went away, or stopped reading, ends it
		}
		text = text[len(part):]
		logsWriteSoon(w)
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
