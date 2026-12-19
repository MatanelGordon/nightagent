package main

import (
	"errors"
	"io"
	"time"
)

// The rows of one step's session for a range. Without an after, the step log
// is read from its start, so that the open tool calls, the attempt, a private
// key over several lines and the reason of a failure are known; the rows
// before the range are read for this but not sent. With an after (Continue,
// Load from and Follow) only the logReadWindow before that row are read, and
// nothing when the session has no new row (specification 7.2).

const (
	logReadWindow = 4 << 20          // read before the row of an after
	logReadSlack  = 10 * time.Minute // a share's clock may differ from NightAgent's
	logReadPeek   = 64               // of the next line, for Pi's retry
)

var logReadNotExact = false

// logReadSession reads the rows of one step log.
type logReadSession struct {
	at     where
	q      logQuery
	after  *logRef
	stats  *logReadStats
	path   string
	file   *logReadFile
	lines  *logReadLines
	times  *logReadTimes
	digest *logDigest
	marks  logReadMarks
	rows   []logRow // of the current line, still to send
	sent   string
	ended  bool
}

func logReadSessionOpen(path string, at where, q logQuery, after *logRef, stats *logReadStats) (*logReadSession, error) {
	s := &logReadSession{at: at, q: q, after: after, stats: stats, path: path}
	if after != nil {
		s.sent = after.String()
	}
	f, err := logReadOpen(path)
	switch {
	case logReadMissing(err) && after != nil:
		stats.note = logReadNoteRemoved
	case logReadLocked(err):
		stats.sessions++
	case err != nil && !logReadMissing(err):
		return nil, err
	}
	if err != nil {
		s.ended = true
		return s, nil
	}
	s.file = f
	if err := s.start(); err != nil {
		f.Close()
		return nil, err
	}
	return s, nil
}

// start finds where to read from, the attempt there and the times from there.
func (s *logReadSession) start() error {
	size := s.file.size()
	s.marks = logReadMarksOf(s.path, s.file.info)
	from := int64(0)
	switch {
	case s.after == nil && s.file.info.ModTime().Before(s.q.From.Add(-logReadSlack)):
		s.ended = true // it ended before the range
		return nil
	case s.after != nil && s.after.Offset >= size:
		s.stats.note = logReadNoteRemoved // not the step log of that row any more
		s.ended = true
		return nil
	case s.after != nil:
		nothing, err := s.nothingNew()
		if err != nil || nothing {
			s.ended = true
			return err
		}
		start, _, err := logReadLineStart(s.file, max(0, s.after.Offset-logReadWindow), s.after.Offset+1)
		if err != nil {
			return err
		}
		from = max(0, start)
	}
	attempt, err := s.marks.attemptsBefore(s.file, from)
	if err != nil {
		return err
	}
	if s.times, err = logReadTimesOf(timesPath(s.path), s.file, from); err != nil {
		return err
	}
	if s.after == nil && !s.q.To.IsZero() && len(s.times.entries) > 0 && s.times.entries[0].off == 0 && s.times.entries[0].ms >= s.q.To.UnixMilli() {
		s.ended = true // it began after the range
		return nil
	}
	s.digest = logDigestOpen(attempt, events.scrubber())
	s.lines = logReadLinesOf(s.file, from, size, logReadMaxLine)
	return nil
}

// nothingNew says whether the row of the after is the last one of the step log,
// by what the last request read, without reading the log again.
func (s *logReadSession) nothingNew() (bool, error) {
	m := s.marks
	if m.file == nil || m.line != s.after.Offset || len(m.parts) == 0 || m.parts[len(m.parts)-1] != s.after.Part {
		return false, nil
	}
	if size := s.file.size(); size > m.lineEnd {
		newline, err := logReadNewline(s.file, m.lineEnd, size)
		return newline < 0, err
	}
	return true, nil
}

func (s *logReadSession) key() logReadKey {
	return logReadKey{session: true, step: s.at.Step, run: s.at.Run}
}

func (s *logReadSession) last() string { return s.sent }

func (s *logReadSession) pop() {
	s.sent = s.rows[0].Ref
	s.rows = s.rows[1:]
}

func (s *logReadSession) close() {
	if s.file == nil {
		return
	}
	if s.digest != nil {
		s.marks.keep(s.path, s.file.info)
	}
	s.file.Close()
	s.file = nil
}

// peek gives the next row to send, or nil at the end.
func (s *logReadSession) peek() (*logRow, error) {
	for len(s.rows) == 0 && !s.ended {
		if err := s.read(); err != nil {
			return nil, err
		}
	}
	if len(s.rows) == 0 {
		return nil, nil
	}
	return &s.rows[0], nil
}

// read digests the next line, and keeps those of its rows that are sent.
func (s *logReadSession) read() error {
	line, at, long, err := s.lines.next()
	if errors.Is(err, io.EOF) {
		s.ended = true
		return nil
	}
	if err != nil {
		return err
	}
	if long {
		s.stats.damaged++ // above what execute itself reads
		return nil
	}
	ms, exact, err := s.times.at(at, s.lines.offset, line)
	if err != nil {
		return err
	}
	if !s.q.To.IsZero() && ms >= s.q.To.UnixMilli() {
		s.ended = true
		return nil
	}
	parts := s.digest.line(line, s.lines.peek(logReadPeek))
	s.marks.saw(at, s.lines.offset, line, parts)
	s.lines.release() // the rows wait for their turn, the line does not
	if s.after == nil && ms < s.q.From.UnixMilli() || s.after != nil && at < s.after.Offset {
		return nil
	}
	if s.after != nil && at == s.after.Offset {
		parts = logReadBehind(parts, s.after.Part)
	}
	for _, part := range parts {
		row := logRow{Ref: logRef{Run: s.at.Run, Step: s.at.Step, Offset: at, Part: part.part}.String(), TS: ms, Level: part.event.Level, Event: part.event.Name,
			Run: s.at.Run, Step: s.at.Step, Message: part.message, Data: part.data, Bytes: int64(len(line))}
		for _, f := range part.event.Fields {
			row.order = append(row.order, f.Name)
		}
		if !exact {
			row.Exact = &logReadNotExact
		}
		s.rows = append(s.rows, row)
	}
	return nil
}

// logReadBehind are the parts of a line behind the one that was sent last. A
// part that is not there any more sends none of them.
func logReadBehind(parts []logDigestPart, sent int) []logDigestPart {
	for i, part := range parts {
		if part.part == sent {
			return parts[i+1:]
		}
	}
	return nil
}
