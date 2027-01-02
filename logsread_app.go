package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// NightAgent's own records for a range: the log files in the order of the time
// in their names, each read from the first record of the range, or from behind
// the row of an after. Records never go back in time, also from one file to the
// next, so the source ends at the first record at or after the end.

// logReadNoteRemoved is the note of a range during which log files were removed.
const logReadNoteRemoved = "Log files were removed while this was loaded"

// logReadRecordHead is the start of every record: its time comes first.
var logReadRecordHead = regexp.MustCompile(`^\{"time":"([^"]+)"`)

// logReadRecord is a record as the reader takes it from a line.
type logReadRecord struct {
	Time     time.Time       `json:"time"`
	Level    string          `json:"level"`
	Event    string          `json:"event"`
	Run      string          `json:"run"`
	Step     string          `json:"step"`
	Schedule string          `json:"schedule"`
	Message  string          `json:"message"`
	Src      string          `json:"src"`
	Data     json.RawMessage `json:"data"`
	Repeats  int             `json:"repeats"`
}

// logReadFilePart is the part of a log file's name that a ref names: its time and
// the number after it.
func logReadFilePart(name string) string {
	return strings.TrimSuffix(strings.TrimPrefix(name, "nightagent-"), ".jsonl")
}

// logReadAppFiles are the regular log files, oldest first. A folder that is not
// there has none.
func logReadAppFiles(folder string) ([]logEntry, error) {
	entries, err := listLogFiles(folder)
	if err != nil && !logReadMissing(err) {
		return nil, err
	}
	var files []logEntry
	for _, entry := range entries {
		if entry.regular {
			files = append(files, entry)
		}
	}
	return files, nil
}

// logReadApp reads the records of a range.
type logReadApp struct {
	q      logQuery
	files  []logEntry // still to read, the current one first
	start  int64      // where the current file is read from; -1 seeks from
	skip   bool       // the line at start is the after row itself
	behind bool       // the source goes on behind an after, whatever its time
	inside bool       // a record of the range was read, so a damaged line is one of the range
	file   *logReadFile
	lines  *logReadLines
	part   string // of the current file, for refs
	row    *logRow
	sent   string // the ref of the last row given, or of the after
	ended  bool
	stats  *logReadStats
	scrub  *scrubber
	names  *scrubber // of runs, steps and schedules, as the log has them
	newest string    // the name of the newest file, whose last line may still be written
}

// logReadStats are what all sources of a range count together.
type logReadStats struct {
	damaged  int
	note     string // logReadNoteRemoved when files were removed meanwhile
	logs     int    // log files that the service may not read
	sessions int    // step logs that the service may not read
}

// text is the note of the end line: what is missing from the range.
func (s *logReadStats) text() string {
	var notes []string
	if s.note != "" {
		notes = append(notes, s.note)
	}
	if s.logs > 0 {
		notes = append(notes, logReadCount(s.logs, "log file", "log files")+" could not be read: permission denied")
	}
	if s.sessions > 0 {
		notes = append(notes, logReadCount(s.sessions, "session", "sessions")+" could not be read: permission denied")
	}
	return strings.Join(notes, ". ")
}

// logReadCount is a number with its noun, such as "1 log file" or "2 log files".
func logReadCount(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// logReadLocked reports whether an error of logReadOpen means that the service
// may not read the file: it belongs to another user, as one that a run-now as
// root wrote (specification 14). Such a file is left out and counted.
func logReadLocked(err error) bool { return errors.Is(err, os.ErrPermission) }

func logReadAppOpen(folder string, q logQuery, after *logRef, stats *logReadStats) (*logReadApp, error) {
	files, err := logReadAppFiles(folder)
	if err != nil {
		return nil, err
	}
	s := &logReadApp{q: q, stats: stats, start: -1}
	if len(files) > 0 {
		s.newest = files[len(files)-1].name
	}
	if after != nil {
		s.sent, s.behind = after.String(), true
		s.files = s.afterFiles(files, *after)
		return s, nil
	}
	for i, file := range files {
		if i+1 < len(files) && files[i+1].at.Before(q.From) {
			continue // it ended before the range
		}
		if !q.To.IsZero() && !file.at.Before(q.To) {
			break
		}
		s.files = append(s.files, file)
	}
	return s, nil
}

// afterFiles gives the files from the one of the after on. If that one is gone,
// the source goes on with the next one, and the range says so.
func (s *logReadApp) afterFiles(files []logEntry, after logRef) []logEntry {
	for i, file := range files {
		if logReadFilePart(file.name) == after.File {
			s.start, s.skip = after.Offset, true
			return files[i:]
		}
	}
	s.stats.note = logReadNoteRemoved
	at, seq := logReadRefTime(after.File)
	for i, file := range files {
		if file.at.After(at) || file.at.Equal(at) && file.seq > seq {
			return files[i:]
		}
	}
	return nil
}

// logReadRefTime is the time and number in the file part of a ref.
func logReadRefTime(part string) (time.Time, int) {
	stamp, number, _ := strings.Cut(part, "-")
	at, _ := time.Parse(logNameLayout, stamp)
	seq, err := strconv.Atoi(number)
	if err != nil {
		seq = 1
	}
	return at, seq
}

func (s *logReadApp) key() logReadKey { return logReadKey{} }
func (s *logReadApp) last() string    { return s.sent }

func (s *logReadApp) close() {
	if s.file != nil {
		s.file.Close()
		s.file = nil
	}
}

// pop drops the row that peek gave.
func (s *logReadApp) pop() {
	s.sent = s.row.Ref
	s.row = nil
}

// peek gives the next row of the range, or nil at its end.
func (s *logReadApp) peek() (*logRow, error) {
	for s.row == nil && !s.ended {
		if s.lines == nil {
			if err := s.openNext(); err != nil || s.ended {
				return nil, err
			}
			continue
		}
		line, at, long, err := s.lines.next()
		if errors.Is(err, io.EOF) {
			if s.lines.partial > 0 && s.files[0].name != s.newest && s.counts() {
				s.stats.damaged++ // half a line that a crash left in an older file
			}
			s.close()
			s.lines, s.files = nil, s.files[1:]
			continue
		}
		if err != nil {
			return nil, err
		}
		if s.skip {
			s.skip = false
			continue
		}
		s.take(line, at, long)
	}
	return s.row, nil
}

// openNext opens the next file and finds where to read it from. A file that
// was removed meanwhile is left out, and the range says so.
func (s *logReadApp) openNext() error {
	if len(s.files) == 0 {
		s.ended = true
		return nil
	}
	f, err := logReadOpen(s.files[0].path)
	switch {
	case logReadMissing(err):
		s.stats.note = logReadNoteRemoved
	case logReadLocked(err):
		s.stats.logs++
	case err != nil:
		return err
	}
	if err != nil {
		s.files, s.start, s.skip = s.files[1:], -1, false
		return nil
	}
	s.inside = s.inside || !s.files[0].at.Before(s.q.From) // every record of a file is at or after the time in its name
	start := s.start
	if start < 0 && s.behind {
		start = 0
	}
	if start < 0 {
		start, err = logReadSeek(f, f.size(), s.before)
		if err != nil {
			f.Close()
			return err
		}
	}
	if start > f.size() {
		start = f.size()
		s.skip = false
	}
	s.file, s.part, s.start = f, logReadFilePart(s.files[0].name), -1
	s.lines = logReadLinesOf(f, start, f.size(), logReadMaxRecord)
	if s.scrub == nil {
		s.scrub, s.names = events.scrubber(), logReadNames()
	}
	return nil
}

// before says whether the head of a line is a record before the range.
func (s *logReadApp) before(head []byte) bool {
	match := logReadRecordHead.FindSubmatch(head)
	if match == nil {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, string(match[1]))
	return err == nil && at.Before(s.q.From)
}

// take makes a row of a line, or counts it as damaged.
func (s *logReadApp) take(line []byte, at int64, long bool) {
	r, ok := logReadRecordOf(line)
	if long || !ok {
		if s.counts() {
			s.stats.damaged++
		}
		return
	}
	if !s.behind && r.Time.Before(s.q.From) {
		return
	}
	s.inside = true
	if !s.q.To.IsZero() && !r.Time.Before(s.q.To) {
		s.ended = true
		return
	}
	ui := strings.HasPrefix(r.Event, "ui.")
	if ui && !s.q.UI || !ui && !s.q.App {
		return
	}
	s.row = s.makeRow(r, line, at)
}

// counts says whether a damaged line here is one of the range: the reader
// starts a little before it, and a line between records before the range is
// none of its own.
func (s *logReadApp) counts() bool { return s.behind || s.inside }

// logReadNames is the scrubber of names, as the log hides the run, step and
// schedule of a record: only the secret values from minNameSecret characters
// on, and the forms of keys. It is events.scrubber with longValues.
func logReadNames() *scrubber {
	events.mu.Lock()
	values := append(events.secretValues(), events.env...)
	environ, reread := events.environ, events.reread
	events.mu.Unlock()
	if reread {
		values = append(values, environmentSecrets(environ())...)
	}
	return newScrubber(longValues(values))
}

// logReadRecordOf reads a record. One without a time or an event is damaged.
func logReadRecordOf(line []byte) (logReadRecord, bool) {
	var r logReadRecord
	if json.Unmarshal(line, &r) != nil || r.Time.IsZero() || r.Event == "" {
		return r, false
	}
	return r, true
}

// makeRow is the row of a record, with its secrets hidden by the scrubber of its
// file. A record of an older release keeps what it has.
func (s *logReadApp) makeRow(r logReadRecord, line []byte, at int64) *logRow {
	hide := func(text string) string { return s.scrub.fresh().text(text) }
	name := func(text string) string { return s.names.fresh().text(text) }
	level := r.Level
	if level == "" {
		level = "info"
		if d := eventNamed(r.Event); d != nil {
			level = d.Level
		}
	}
	row := &logRow{
		Ref: "a:" + s.part + ":" + strconv.FormatInt(at, 10), TS: r.Time.UnixMilli(), Level: level, Event: r.Event,
		Run: name(r.Run), Step: name(r.Step), Schedule: name(r.Schedule), Message: hide(r.Message), Src: r.Src,
		Repeats: r.Repeats, Bytes: int64(len(line)),
	}
	if strings.HasPrefix(r.Event, "ui.") {
		row.Origin = "ui"
	}
	if data, order := logReadFields(r.Data, hide); len(data) > 0 {
		row.Data, row.order = data, order
	}
	return row
}

// logReadFields are the fields of a record with every text in them hidden,
// and their names in the order of the record.
func logReadFields(raw json.RawMessage, hide func(string) string) (fields, []string) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if open, err := decoder.Token(); err != nil || open != json.Delim('{') {
		return nil, nil
	}
	clean, order := fields{}, []string{}
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		var value any
		if err != nil || !ok || decoder.Decode(&value) != nil {
			return nil, nil
		}
		clean[name] = logReadHide(value, hide)
		order = append(order, name)
	}
	return clean, order
}

// logReadHide hides the texts in a value of JSON.
func logReadHide(value any, hide func(string) string) any {
	switch v := value.(type) {
	case string:
		return hide(v)
	case []any:
		items := make([]any, len(v))
		for i, item := range v {
			items[i] = logReadHide(item, hide)
		}
		return items
	case map[string]any:
		items := make(map[string]any, len(v))
		for key, item := range v {
			items[key] = logReadHide(item, hide)
		}
		return items
	}
	return value
}
