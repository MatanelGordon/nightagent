package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// The full text of one row, or its original line, in parts of characters,
// with its secrets hidden (specification 11, api/logs/raw). Only a line that
// begins where the ref says is read; anything else is a 404.

// logRaw gives length characters from offset of the readable text of a row
// (view text) or of its original line (view line).
func (e *engine) logRaw(text, view string, offset, length int) (logText, error) {
	whole, err := e.logRawText(text, view)
	if err != nil {
		return logText{}, err
	}
	return logRawPart(whole, offset, length), nil
}

// logRawText is all of the readable text of a row, or of its original line,
// with its secrets hidden. A text that was made from the same file before is
// used again (logsread_rawkeep.go).
func (e *engine) logRawText(text, view string) (string, error) {
	ref, err := parseLogRef(text)
	if err != nil {
		return "", logsMistake("ref %v", err)
	}
	var f *logReadFile
	if ref.App() {
		f, err = e.logRawRecordFile(ref)
	} else {
		f, err = e.logRawSessionFile(ref)
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	if kept, ok := logRawKeptText(ref.String(), view, f); ok {
		return kept, nil
	}
	whole, stable := "", true
	if ref.App() {
		whole, err = logRawRecord(f, ref, view)
	} else {
		whole, stable, err = logRawSession(f, ref, view)
	}
	if err != nil {
		return "", err
	}
	logRawKeep(logRawEntry{ref: ref.String(), view: view, file: f.info, stable: stable, text: whole})
	return whole, nil
}

// logRawOpen opens the file of a ref. One that is gone is a 404.
func logRawOpen(path string) (*logReadFile, error) {
	f, err := logReadOpen(path)
	if logReadMissing(err) {
		return nil, errLogGone
	}
	return f, err
}

// logRawPart is length characters of a text from offset, never half of one.
func logRawPart(text string, offset, length int) logText {
	total := utf8.RuneCountInString(text)
	start := min(offset, total)
	end := min(start+length, total)
	begin := len(logDigestHead(text, start))
	part := logDigestHead(text[begin:], end-start)
	next := end
	if end >= total {
		next = 0
	}
	return logText{Text: part, Next: next, Total: total}
}

// logRawLine reads the whole line that begins at offset, or says that none does.
func logRawLine(f *logReadFile, offset int64, max int) ([]byte, []byte, error) {
	if offset > 0 {
		before := make([]byte, 1)
		if _, err := f.ReadAt(before, offset-1); err != nil || before[0] != '\n' {
			return nil, nil, logReadGone("no line of the log begins at this position")
		}
	}
	lines := logReadLinesOf(f, offset, f.size(), max)
	line, _, long, err := lines.next()
	if errors.Is(err, io.EOF) || long {
		return nil, nil, logReadGone("no whole line of the log begins at this position")
	}
	if err != nil {
		return nil, nil, err
	}
	return bytes.Clone(line), bytes.Clone(lines.peek(logReadPeek)), nil
}

// logRawRecordFile opens the log file of a record's ref.
func (e *engine) logRawRecordFile(ref logRef) (*logReadFile, error) {
	e.mu.Lock()
	folder := e.s.folder("logs")
	e.mu.Unlock()
	files, err := logReadAppFiles(folder)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if logReadFilePart(file.name) == ref.File {
			return logRawOpen(file.path)
		}
	}
	return nil, errLogGone
}

// logRawRecord is a record: its line, or its message with every field.
func logRawRecord(f *logReadFile, ref logRef, view string) (string, error) {
	line, _, err := logRawLine(f, ref.Offset, logReadMaxRecord)
	if err != nil {
		return "", err
	}
	hide := events.scrubber()
	r, ok := logReadRecordOf(line)
	if view == "line" || !ok {
		return logRawHideLine(line, hide), nil
	}
	app := &logReadApp{part: ref.File, scrub: hide}
	return logRawRecordText(app.makeRow(r, line, ref.Offset)), nil
}

// logRawRecordText is a record as a person reads it: the message, then each
// field on a line of its own.
func logRawRecordText(row *logRow) string {
	var b strings.Builder
	b.WriteString(row.Message)
	keys := logReadOrder(row.order, row.Data)
	if len(keys) > 0 {
		b.WriteString("\n")
	}
	for _, key := range keys {
		value, ok := row.Data[key].(string)
		if !ok {
			value = recordJSON(row.Data[key])
		}
		b.WriteString("\n" + key + ": " + value)
	}
	return b.String()
}

// logRawSessionFile opens the step log of a session row's ref.
func (e *engine) logRawSessionFile(ref logRef) (*logReadFile, error) {
	e.mu.Lock()
	results := e.s.folder("results")
	r := e.getRun(ref.Run)
	var at where
	if r != nil && r.getStep(ref.Step) != nil {
		at = where{Run: r.ID, Step: r.getStep(ref.Step).Name}
	}
	e.mu.Unlock()
	if at.Run == "" || !safeName(at.Run) || !safeName(at.Step) {
		return nil, logsMistake("ref %q is not a row of a known run", ref.String())
	}
	return logRawOpen(logReadStepLog(results, at))
}

// logRawSession is a line of a step log, or the full text of one of its rows.
// A row of the line alone gives its text; a failed session, whose reason
// comes from the lines before it, and a plain line, which may be inside a
// private key, are read with the logReadWindow before them. stable says that
// the text stays the same when the log grows: a row of Pi depends on the start
// of the line after it, which is then all there.
func logRawSession(f *logReadFile, ref logRef, view string) (string, bool, error) {
	line, next, err := logRawLine(f, ref.Offset, logReadMaxLine)
	if err != nil {
		return "", false, err
	}
	stable := view == "line" || len(next) >= logReadPeek || bytes.IndexByte(next, '\n') >= 0
	if _, isJSON := logDigestRead(line); isJSON {
		if view == "line" {
			return logRawHideLine(line, events.scrubber()), stable, nil
		}
		parts := logDigestOpen(0, events.scrubber()).line(line, next)
		if part, found := logRawFind(parts, ref.Part); found && part.event != sessionFailed {
			return logRawPartText(part), stable, nil
		}
	}
	text, err := logRawWithBefore(f, ref, line, next, view)
	return text, stable, err
}

// logRawWithBefore digests the lines before a line, then the line.
func logRawWithBefore(f *logReadFile, ref logRef, line, next []byte, view string) (string, error) {
	start, _, err := logReadLineStart(f, max(0, ref.Offset-logReadWindow), ref.Offset+1)
	if err != nil {
		return "", err
	}
	d := logDigestOpen(0, events.scrubber())
	lines := logReadLinesOf(f, max(0, start), ref.Offset, logReadMaxLine)
	for {
		before, _, long, err := lines.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		if !long {
			d.line(before, lines.peek(logReadPeek))
		}
	}
	if _, isJSON := logDigestRead(line); !isJSON {
		text := d.scrub.line(string(line)) // the whole line, with the private key that may be open
		if view == "text" {
			for _, prefix := range []string{"[NightAgent] ", "[stderr] "} {
				text = strings.TrimPrefix(text, prefix)
			}
		}
		return text, nil
	}
	part, found := logRawFind(d.line(line, next), ref.Part)
	if !found {
		return "", logReadGone("this row is not in its line any more")
	}
	return logRawPartText(part), nil
}

func logRawFind(parts []logDigestPart, number int) (logDigestPart, bool) {
	for _, part := range parts {
		if part.part == number {
			return part, true
		}
	}
	return logDigestPart{}, false
}

// logRawPartText is the full text of a row with its secrets hidden. A row
// whose text is its line of JSON is hidden as that line is.
func logRawPartText(part logDigestPart) string {
	if part.line {
		return logRawHideLine([]byte(part.full), events.scrubber())
	}
	return events.scrubber().text(part.full)
}

// logRawHideLine is a line with its secrets hidden. A line of JSON keeps its
// keys and their order, and every text in it is hidden after it was read, so
// that a secret with a quote or a backslash is found too.
func logRawHideLine(line []byte, s *scrubber) string {
	if hidden, ok := logRawHideJSON(line, s); ok {
		return hidden
	}
	return s.line(string(line))
}

// logRawHideJSON writes a value of JSON again with each text hidden.
func logRawHideJSON(line []byte, s *scrubber) (string, bool) {
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.UseNumber()
	var b strings.Builder
	type level struct {
		object bool
		count  int
	}
	var stack []level
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", false
		}
		key := false
		if n := len(stack); n > 0 {
			top := &stack[n-1]
			_, closing := token.(json.Delim)
			closing = closing && (token == json.Delim('}') || token == json.Delim(']'))
			if !closing {
				key = top.object && top.count%2 == 0
				switch {
				case key && top.count > 0, !top.object && top.count > 0:
					b.WriteByte(',')
				case top.object && !key:
					b.WriteByte(':')
				}
				top.count++
			}
		}
		switch v := token.(type) {
		case json.Delim:
			b.WriteString(v.String())
			if v == '{' || v == '[' {
				stack = append(stack, level{object: v == '{'})
			} else {
				stack = stack[:len(stack)-1]
			}
		case string:
			if !key {
				v = s.fresh().text(v)
			}
			b.WriteString(recordJSON(v))
		case nil:
			b.WriteString("null")
		default:
			b.WriteString(recordJSON(v))
		}
	}
	return b.String(), len(stack) == 0 && b.Len() > 0
}
