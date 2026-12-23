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
// Load from and Follow) the reader goes on where the request that sent that
// row ended, with what it knew there (logsread_resume.go), or else reads the
// logReadWindow before that row, and nothing when the session has no new row
// (specification 7.2).

const (
	defaultLogReadWindow = 4 << 20
	logReadSlack         = 10 * time.Minute // a share's clock may differ from NightAgent's
	logReadPeek          = 64               // of the next line, for Pi's retry
)

var (
	logReadWindow   int64 = defaultLogReadWindow // read before the row of an after
	logReadNotExact       = false
)

// logReadSession reads the rows of one step log.
type logReadSession struct {
	at      where
	step    logReadStep // as run.json says
	attempt int         // the attempt before the line of the after's row, given to the digest there; -1 when it knows
	q       logQuery
	after   *logRef
	stats   *logReadStats
	path    string
	file    *logReadFile
	lines   *logReadLines
	times   *logReadTimes
	digest  *logDigest
	ids     *logIDs // the sessions of the lines, read as far as a row needs
	marks   logReadMarks
	rows    []logRow // of the current line, still to send
	held    []logRow // rows of the last request at or after to, kept for the next one
	sent    string
	secrets string // logReadSecretsKey before the rows were made
	ended   bool
	begin   int64             // where this request began to read the log
	end     int64             // where the line after the last one digested begins
	timed   logReadTimesState // the times there
	whole   bool              // read from the start of the log to its end, without a limit or a failure
	failed  bool              // reading failed, so what it read is not kept
}

func logReadSessionOpen(path string, at where, step logReadStep, q logQuery, after *logRef, stats *logReadStats) (*logReadSession, error) {
	s := &logReadSession{at: at, step: step, attempt: -1, q: q, after: after, stats: stats, path: path}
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

// start finds where to read from: the start of the log, behind the row where
// the last request behind the same after ended, or a window before the after.
func (s *logReadSession) start() error {
	s.marks = logReadMarksOf(s.path, s.file.info)
	s.secrets = logReadSecretsKey() // before any row is made
	switch resume := s.marks.resume; {
	case s.after == nil && s.file.info.ModTime().Before(s.q.From.Add(-logReadSlack)):
		s.ended = true // it ended before the range
	case s.after == nil && s.marks.quietBefore(s.file.info, s.q.From.UnixMilli()):
		s.ended = true // it was read as it is, and has no line in the range
	case s.after == nil:
		return s.fromStart()
	case s.after.Offset >= s.file.size():
		s.stats.note = logReadNoteRemoved // not the step log of that row any more
		s.ended = true
	case resume != nil && resume.sent == s.after.String() && resume.secrets == s.secrets:
		return s.goOn(*resume)
	default:
		nothing, err := s.nothingNew()
		if err != nil || nothing {
			s.ended = true
			return err
		}
		return s.fromWindow()
	}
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
	if s.digest != nil && !s.failed {
		s.marks.calls = s.digest.openCalls()
		s.marks.resume = s.resumeHere()
		s.marks.quiet = 0
		if s.whole {
			s.marks.quiet = s.times.last + 1
		}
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
		s.ended, s.whole = true, s.begin == 0
		return nil
	}
	if err != nil {
		s.failed = true
		return err
	}
	if s.attempt >= 0 && at >= s.after.Offset {
		s.digest.attempt, s.attempt = s.attempt, -1
	}
	ms, exact, err := s.times.at(at, s.lines.offset, line)
	if err != nil {
		s.failed = true
		return err
	}
	if !s.q.To.IsZero() && ms >= s.q.To.UnixMilli() {
		s.ended = true
		return nil
	}
	s.idsOf().observe(line, at, s.lines.offset, long)
	if waits, err := s.waits(at, ms, long); err != nil || waits {
		s.ended, s.failed = true, err != nil
		return err // the next request reads this line again
	}
	if long {
		if s.inRange(at, ms) {
			s.stats.damaged++ // above what execute itself reads
		}
		s.marks.saw(at, s.lines.offset, nil, nil)
		s.end, s.timed = s.lines.offset, s.times.state()
		return nil
	}
	s.digest.at = at
	parts := s.digest.line(line, s.lines.peek(logReadPeek))
	s.marks.saw(at, s.lines.offset, line, parts)
	s.end, s.timed = s.lines.offset, s.times.state()
	s.lines.release() // the rows wait for their turn, the line does not
	if !s.inRange(at, ms) {
		return nil
	}
	if s.after != nil && at == s.after.Offset {
		parts = logReadBehind(parts, s.after.Part)
	}
	session := ""
	if len(parts) > 0 {
		if session, err = s.idsOf().session(s.file, at, s.step.session); err != nil {
			s.failed = true
			return err
		}
		session = s.digest.scrub.fresh().text(session) // the harness names it, so it is hidden as its line is
	}
	for _, part := range parts {
		row := logRow{Ref: logRef{Run: s.at.Run, Step: s.at.Step, Offset: at, Part: part.part}.String(), TS: ms, Level: part.event.Level, Event: part.event.Name,
			Run: s.at.Run, Step: s.at.Step, Session: session, Message: part.message, Data: part.data, Bytes: int64(len(line))}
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

// waits says whether the line at at, of time ms, and the rest wait for the next
// request, as the lines at or after to do: its rows are sent, its step is
// running, and its attempt began less than logIDsWait ago without its harness
// having said its session yet. A download does not wait.
func (s *logReadSession) waits(at, ms int64, long bool) (bool, error) {
	if long || !s.step.running || s.q.Format != "" || !s.inRange(at, ms) {
		return false, nil
	}
	return s.idsOf().waits(s.file, at, s.step.session, time.Now())
}

// idsOf are the sessions of the lines that this request reads: those of every
// request, when what they scanned reaches as far as logReadWindow before where
// it began to read, or else, after a restart, its own from there on. The next
// request behind its last row goes on with the same ones.
func (s *logReadSession) idsOf() *logIDs {
	if s.ids == nil {
		s.ids = logIDsOf(s.path, s.file)
		if s.begin-s.ids.scanned.Load() > logReadWindow {
			s.ids = logIDsFrom(s.file, s.begin)
		}
	}
	return s.ids
}

// inRange says whether the line at at, of time ms, is sent: from from on, or
// with an after from its row on. The lines before it are read for the state.
func (s *logReadSession) inRange(at, ms int64) bool {
	if s.after != nil {
		return at >= s.after.Offset
	}
	return ms >= s.q.From.UnixMilli()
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
