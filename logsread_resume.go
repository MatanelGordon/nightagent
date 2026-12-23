package main

import (
	"errors"
	"io"
)

// Where the reader of a session begins (logsread_session.go): at the start of
// the step log, behind the row where the last request behind the same after
// ended, with what it knew there, or from logReadWindow before the after,
// seeded with what the marks know of the lines before that window.

// fromStart reads the step log from its start.
func (s *logReadSession) fromStart() error {
	times, err := logReadTimesOf(timesPath(s.path), s.file, 0, 0)
	if err != nil {
		return err
	}
	if !s.q.To.IsZero() && len(times.entries) > 0 && times.entries[0].off == 0 && times.entries[0].ms >= s.q.To.UnixMilli() {
		s.ended = true // it began after the range
		return nil
	}
	s.read0(0, times, logDigestOpen(0, events.scrubber()))
	return nil
}

// fromWindow reads from logReadWindow before the row of the after. The times
// go on from the last line before the window whose time is known, and the
// digest knows the open calls before it that the marks kept. The attempt is
// counted in the lines before the window, when the marks know them or miss at
// most another logReadWindow of them. After a restart they know nothing of a
// longer log, which is not read (specification 7.2, A21): the attempt is then
// that of run.json, less the attempts that begin from the after's row on.
func (s *logReadSession) fromWindow() error {
	start, _, err := logReadLineStart(s.file, max(0, s.after.Offset-logReadWindow), s.after.Offset+1)
	if err != nil {
		return err
	}
	from := max(0, start)
	attempt, seed := 0, (*logReadMark)(nil)
	if from-s.marks.scanned <= logReadWindow {
		if attempt, err = s.marks.attemptsBefore(s.file, from); err != nil {
			return err
		}
		seed = s.marks.attemptBefore(from)
	} else if s.attempt, err = s.attemptOfAfter(); err != nil {
		return err
	}
	times, err := logReadTimesOf(timesPath(s.path), s.file, from, 0)
	if err != nil {
		return err
	}
	times.seed(seed)
	d := logDigestOpen(attempt, events.scrubber())
	d.seed(s.marks.calls, from)
	d.window = from > 0
	s.read0(from, times, d)
	return nil
}

// attemptOfAfter is the attempt of the digest just before the line of the
// after's row: the attempts of run.json less the attempt lines from there on.
func (s *logReadSession) attemptOfAfter() (int, error) {
	lines := logReadLinesOf(s.file, s.after.Offset, s.file.size(), logReadHead)
	later := 0
	for {
		line, _, long, err := lines.next()
		if errors.Is(err, io.EOF) {
			return max(0, s.step.attempts-later), nil
		}
		if err != nil {
			return 0, err
		}
		if !long && logReadAttemptTime.Match(line) {
			later++
		}
	}
}

// goOn reads behind the row where the last request ended: first the rows it
// made and did not send, then the lines after it.
func (s *logReadSession) goOn(r logReadResume) error {
	times, err := logReadTimesOf(timesPath(s.path), s.file, r.end, r.times.floor)
	if err != nil {
		return err
	}
	times.goOn(r.times)
	s.ids = r.ids
	for i, row := range r.rows {
		if !s.q.To.IsZero() && row.TS >= s.q.To.UnixMilli() {
			s.ended = true
			s.held = r.rows[i:] // not sent at this to, but by the next request behind the same row
			break
		}
		s.rows = append(s.rows, row)
	}
	s.read0(r.end, times, logDigestResume(r.digest, events.scrubber()))
	return nil
}

// read0 sets where the lines are read from, their times and their digest.
func (s *logReadSession) read0(from int64, times *logReadTimes, d *logDigest) {
	s.begin, s.end, s.times, s.digest, s.timed = from, from, times, d, times.state()
	s.lines = logReadLinesOf(s.file, from, s.file.size(), logReadMaxLine)
}

// resumeHere is where the next request behind the last row sent goes on, or
// nil when it cannot: nothing was sent, too many rows wait, or what the
// harness said is too long to keep, or the attempt of the after's row is not
// known yet. The rows that wait are those not sent, then those that the end of
// this range held back.
func (s *logReadSession) resumeHere() *logReadResume {
	if s.sent == "" || len(s.rows)+len(s.held) > logReadKeptRows || s.attempt >= 0 {
		return nil
	}
	st, small := s.digest.state()
	if !small {
		return nil
	}
	rows := append(append([]logRow(nil), s.rows...), s.held...)
	return &logReadResume{sent: s.sent, secrets: s.secrets, end: s.end, rows: rows, digest: st, times: s.timed, ids: s.ids}
}
