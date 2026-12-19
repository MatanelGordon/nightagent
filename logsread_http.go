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
