package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Downloads of the Activity page (specification F9): the whole range as JSON lines
// or plain text without the limits of a load, and a run as ZIP
// (logsdownload_zip.go). logsapi.go has checked the parameters and holds a
// place of the four. Nothing is written to the disk: the file is made while
// it is sent, and a client that goes away ends it.

// logDownloadFlush is how much is sent at once.
const logDownloadFlush = 64 << 10

// logDownload writes the range of q as a file, or with q.Run that run as ZIP.
func (e *engine) logDownload(w http.ResponseWriter, r *http.Request, q logQuery) {
	if q.Run != "" {
		e.logDownloadRun(w, r, q.Run)
		return
	}
	e.mu.Lock()
	zone := e.s.zone
	e.mu.Unlock()
	logDownloadFile(w, r, q, zone, e.logRange)
}

// logDownloadFile writes the range that read gives as a file.
func logDownloadFile(w http.ResponseWriter, r *http.Request, q logQuery, zone *time.Location, read logsReader) {
	extension, kind := "jsonl", "application/x-ndjson; charset=utf-8"
	if q.Format == "text" {
		extension, kind = "txt", "text/plain; charset=utf-8"
	}
	out := logDownloadOpen(w, kind, "nightagent-"+q.From.UTC().Format("20060102T150405Z")+"."+extension)
	file := &logDownloadRange{out: out, format: q.Format, zone: zone, q: q}
	end, err := read(r.Context(), q, file.row)
	if err == nil {
		err = file.end(end)
	}
	out.finish(r, err)
}

// finish sends what is left, or answers an error: with its status before the
// first byte, and after it with request.failed, unless the client went away.
func (o *logDownloadWriter) finish(r *http.Request, err error) {
	if err != nil && !o.started {
		logsFailedEarly(o.w, r, err)
		return
	}
	if sent := o.buf.Flush(); err == nil {
		err = sent
	}
	logsBroken(r, err, o.failed)
}

// logDownloadWriter sends a file, with its headers before its first byte.
type logDownloadWriter struct {
	w          http.ResponseWriter
	buf        *bufio.Writer
	kind, name string
	started    bool
	failed     error // the client went away
}

func logDownloadOpen(w http.ResponseWriter, kind, name string) *logDownloadWriter {
	out := &logDownloadWriter{w: w, kind: kind, name: name}
	out.buf = bufio.NewWriterSize(out, logDownloadFlush)
	return out
}

func (o *logDownloadWriter) Write(p []byte) (int, error) {
	if o.failed != nil {
		return 0, o.failed
	}
	if !o.started {
		o.started = true
		o.w.Header().Set("Content-Type", o.kind)
		o.w.Header().Set("Content-Disposition", `attachment; filename="`+o.name+`"`)
	}
	logsWriteSoon(o.w)
	n, err := o.w.Write(p)
	if err != nil {
		o.failed = err
		return n, err
	}
	logsFlush(o.w)
	return n, nil
}

// logDownloadRange writes the lines of a range as a file.
type logDownloadRange struct {
	out    *logDownloadWriter
	format string
	zone   *time.Location
	q      logQuery
	begun  bool
}

// begin writes the first line, which says how to know that the file is complete.
func (f *logDownloadRange) begin() error {
	f.begun = true
	to := "now"
	if !f.q.To.IsZero() {
		to = f.q.To.In(f.zone).Format("2006-01-02 15:04:05")
	}
	note := fmt.Sprintf("NightAgent log from %s to %s (%s). This file is complete only when its last line gives the number of rows.", f.q.From.In(f.zone).Format("2006-01-02 15:04:05"), to, f.zone)
	if f.format == "text" {
		return f.line("# " + note)
	}
	return f.line(`{"note":` + recordJSON(note) + `}`)
}

func (f *logDownloadRange) line(text string) error {
	_, err := f.out.buf.WriteString(text + "\n")
	return err
}

// row writes a row. The state line of a range is not part of the file.
func (f *logDownloadRange) row(row logRow) error {
	if !f.begun {
		if err := f.begin(); err != nil {
			return err
		}
	}
	if row.State != nil {
		return nil
	}
	if f.format == "text" {
		return f.line(logDownloadText(row, f.zone))
	}
	b, err := json.Marshal(row)
	if err != nil {
		return err
	}
	return f.line(string(b))
}

// end writes the last line with the number of rows.
func (f *logDownloadRange) end(end logEnd) error {
	if !f.begun {
		if err := f.begin(); err != nil {
			return err
		}
	}
	if f.format != "text" {
		text := fmt.Sprintf(`{"end":true,"rows":%d,"damaged":%d`, end.Rows, end.Damaged)
		if end.Note != "" {
			text += `,"note":` + recordJSON(end.Note)
		}
		return f.line(text + "}")
	}
	text := fmt.Sprintf("# End: %d rows.", end.Rows)
	if end.Damaged > 0 {
		text += fmt.Sprintf(" %d damaged lines were skipped.", end.Damaged)
	}
	if end.Note != "" {
		text += " " + end.Note + "."
	}
	return f.line(text)
}

// logDownloadText is a row as a line of text: its time in NightAgent's
// timezone, with ≈ when it is estimated, then the line of the journal.
func logDownloadText(row logRow, zone *time.Location) string {
	stamp := time.UnixMilli(row.TS).In(zone).Format("2006-01-02 15:04:05.000")
	if row.Exact != nil && !*row.Exact {
		stamp = "≈" + stamp
	}
	d := eventNamed(row.Event)
	for _, session := range sessionEvents {
		if session.Name == row.Event {
			d = session
		}
	}
	text := stamp + " " + journalLine(record{Level: row.Level, Event: row.Event, Run: row.Run, Step: row.Step, Schedule: row.Schedule, Message: row.Message, Data: row.Data, def: d})
	if row.Session != "" {
		text += " session=" + row.Session
	}
	if row.Repeats > 0 {
		text += " repeats=" + strconv.Itoa(row.Repeats)
	}
	return strings.ReplaceAll(text, "\n", " ")
}
