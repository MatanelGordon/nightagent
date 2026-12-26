package main

import (
	"bytes"
	"errors"
	"io"
	"time"
)

// How much a range is before it is loaded: the bytes the server would read for
// each source, exact, and the rows, estimated from them.

const logReadSample = 64 << 10 // read to estimate the size of a line

// logSize says how many bytes and rows the range has, per source.
func (e *engine) logSize(q logQuery) (logSize, error) {
	plan := e.logReadPlan(q)
	size := logSize{Sources: []logSourceSize{}}
	if q.App || q.UI {
		app, err := logReadAppSize(plan.logs, q)
		if err != nil {
			return size, err
		}
		size.Sources = append(size.Sources, app)
	}
	states := map[where]string{}
	for _, step := range plan.state.Steps {
		states[where{Run: step.Run, Step: step.Step}] = step.Session
	}
	for _, at := range plan.sessions {
		source, err := logReadSessionSize(plan.results, at, q)
		if err != nil {
			return size, err
		}
		if state, known := states[at]; known {
			source.Session = state
		}
		size.Sources = append(size.Sources, source)
	}
	for _, source := range size.Sources {
		size.Bytes += source.Bytes
		size.Rows += source.Rows
	}
	return size, nil
}

// logReadAppSize is the part of each log file that holds the range.
func logReadAppSize(folder string, q logQuery) (logSourceSize, error) {
	source := logSourceSize{Source: "app"}
	if q.UI && !q.App {
		source.Source = "ui"
	}
	stats := &logReadStats{}
	app, err := logReadAppOpen(folder, q, nil, stats)
	if err != nil {
		return source, err
	}
	if q.App != q.UI {
		defer app.close()
		for {
			row, err := app.peek()
			if err != nil {
				return source, err
			}
			if row == nil {
				return source, nil
			}
			source.Bytes += row.Bytes + 1 // records in a log file end with a newline
			source.Rows++
			app.pop()
		}
	}
	for _, entry := range app.files {
		f, err := logReadOpen(entry.path)
		if logReadMissing(err) || logReadLocked(err) {
			continue // the range leaves it out, and says so
		}
		if err != nil {
			return source, err
		}
		bytes, rows, err := logReadFileSize(f, q)
		f.Close()
		if err != nil {
			return source, err
		}
		source.Bytes += bytes
		source.Rows += rows
	}
	return source, nil
}

// logReadFileSize is the bytes of the records of a file from q.From to q.To, and
// the rows estimated from the lines of their start.
func logReadFileSize(f *logReadFile, q logQuery) (int64, int64, error) {
	start, err := logReadRecordAt(f, q.From)
	if err != nil {
		return 0, 0, err
	}
	end := f.size()
	if !q.To.IsZero() {
		if end, err = logReadRecordAt(f, q.To); err != nil {
			return 0, 0, err
		}
	}
	if end <= start {
		return 0, 0, nil
	}
	rows, err := logReadEstimate(f, start, end)
	return end - start, rows, err
}

// logReadRecordAt is where the first record at or after at begins.
func logReadRecordAt(f *logReadFile, at time.Time) (int64, error) {
	app := &logReadApp{q: logQuery{From: at}}
	from, err := logReadSeek(f, f.size(), app.before)
	if err != nil {
		return 0, err
	}
	lines := logReadLinesOf(f, from, f.size(), logReadHead)
	for {
		line, offset, _, err := lines.next()
		if errors.Is(err, io.EOF) {
			return lines.offset, nil
		}
		if err != nil {
			return 0, err
		}
		if !app.before(line) {
			return offset, nil
		}
	}
}

// logReadEstimate is the number of lines from start to end, estimated from the
// lines at start.
func logReadEstimate(f *logReadFile, start, end int64) (int64, error) {
	if end <= start {
		return 0, nil
	}
	sample := make([]byte, min(int64(logReadSample), end-start))
	n, err := f.ReadAt(sample, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return 0, err
	}
	lines := int64(bytes.Count(sample[:n], []byte("\n")))
	if lines == 0 {
		return 1, nil
	}
	return (end - start) * lines / int64(n), nil
}

// logReadSessionSize is the step log, which a range reads whole when it
// overlaps the range, and its rows: its lines in the range.
func logReadSessionSize(results string, at where, q logQuery) (logSourceSize, error) {
	source := logSourceSize{Source: at.Run + "/" + at.Step, Session: "none"}
	path := logReadStepLog(results, at)
	f, err := logReadOpen(path)
	if logReadMissing(err) || logReadLocked(err) {
		return source, nil
	}
	if err != nil {
		return source, err
	}
	defer f.Close()
	source.Session = "kept"
	if f.info.ModTime().Before(q.From.Add(-logReadSlack)) {
		return source, nil
	}
	times, err := logReadTimesOf(timesPath(path), f, 0, 0)
	if err != nil {
		return source, err
	}
	if len(times.entries) > 0 && times.entries[0].off == 0 && !q.To.IsZero() && times.entries[0].ms >= q.To.UnixMilli() {
		return source, nil // it began after the range
	}
	var inside, untimedFrom int64
	first := int64(-1)
	for _, entry := range times.entries {
		if entry.ms >= q.From.UnixMilli() && (q.To.IsZero() || entry.ms < q.To.UnixMilli()) {
			inside++
			if first < 0 {
				first = entry.off
			}
		}
		untimedFrom = entry.off + 1
	}
	if untimedFrom > 0 {
		newline, err := logReadNewline(f, untimedFrom-1, f.size())
		if err != nil {
			return source, err
		}
		untimedFrom = f.size()
		if newline >= 0 {
			untimedFrom = newline + 1
		}
	}
	untimed, err := logReadEstimate(f, untimedFrom, f.size())
	if err != nil {
		return source, err
	}
	if first < 0 {
		first = untimedFrom
	}
	share, err := logReadRowsPerLine(f, first)
	source.Bytes, source.Rows = f.size(), int64(float64(inside+untimed)*share+0.5)
	return source, err
}

// logReadRowsPerLine is how many rows a line of a step log gives, from the
// lines from start on: Pi and Copilot write many lines that give none.
func logReadRowsPerLine(f *logReadFile, start int64) (float64, error) {
	d := logDigestOpen(0, newScrubber(nil))
	lines := logReadLinesOf(f, start, min(f.size(), start+4*logReadSample), logReadMaxLine)
	read, rows := 0, 0
	for {
		line, _, long, err := lines.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
		read++
		if !long {
			rows += len(d.line(line, lines.peek(logReadPeek)))
		}
	}
	if read == 0 {
		return 1, nil
	}
	return float64(rows) / float64(read), nil
}
