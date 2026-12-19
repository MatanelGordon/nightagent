package main

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strconv"
	"time"
)

// The time of each line of a step log (specification 7.1). The .times file
// beside it has "<offset> <unix ms>" for each line it could write. A line
// without an entry gets an estimate: its attempt begins at its own line
// "[NightAgent] attempt at …" and ends where the next one begins, or at the
// first line with an entry, or at the last change of the file; the lines in
// between are spread by their position. Times never go back.

// logReadAttemptTime is the time that an attempt line states.
var logReadAttemptTime = regexp.MustCompile(`^\[NightAgent\] attempt at (\S+) \(resuming: (?:true|false)\)`)

// logReadMark is a line whose time is known: from .times, from an attempt line,
// or the end of the file with the time it last changed.
type logReadMark struct {
	off, ms int64
}

// logReadTimes gives the time of each line of one step log, in order.
type logReadTimes struct {
	entries []logReadMark // of .times, in order, without a time that goes back
	i       int           // the first entry not passed yet
	log     io.ReaderAt
	end     logReadMark // the size of the log and the time it last changed
	prev    *logReadMark
	next    *logReadMark // where the estimate of the lines up to it ends
	last    int64        // the time of the line before
}

// logReadTimesOf reads the entries of a .times file from the first one at or
// behind start. A file that is missing or damaged has fewer.
func logReadTimesOf(path string, log *logReadFile, start int64) (*logReadTimes, error) {
	t := &logReadTimes{log: log, end: logReadMark{off: log.size(), ms: log.info.ModTime().UnixMilli()}}
	f, err := logReadOpen(path)
	if logReadMissing(err) || logReadLocked(err) {
		return t, nil // estimated times
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	from, err := logReadSeek(f, f.size(), func(head []byte) bool {
		mark, ok := logReadTimesLine(head)
		return ok && mark.off < start
	})
	if err != nil {
		return nil, err
	}
	lines := logReadLinesOf(f, from, f.size(), logReadHead)
	for {
		line, _, long, err := lines.next()
		if errors.Is(err, io.EOF) {
			return t, nil
		}
		if err != nil {
			return nil, err
		}
		mark, ok := logReadTimesLine(line)
		if long || !ok || mark.off < start || mark.off >= t.end.off {
			continue
		}
		if n := len(t.entries); n > 0 {
			if mark.off <= t.entries[n-1].off {
				continue
			}
			mark.ms = max(mark.ms, t.entries[n-1].ms) // a clock that went back
		}
		t.entries = append(t.entries, mark)
	}
}

// logReadTimesLine reads "<offset> <unix ms>".
func logReadTimesLine(line []byte) (logReadMark, bool) {
	offset, ms, found := bytes.Cut(bytes.TrimSpace(line), []byte(" "))
	off, errOff := strconv.ParseInt(string(offset), 10, 64)
	at, errAt := strconv.ParseInt(string(ms), 10, 64)
	return logReadMark{off: off, ms: at}, found && errOff == nil && errAt == nil && off >= 0 && at > 0
}

// logReadAttemptMs is the time that an attempt line states, if it is one.
func logReadAttemptMs(line []byte) (int64, bool) {
	match := logReadAttemptTime.FindSubmatch(line)
	if match == nil {
		return 0, false
	}
	at, err := time.Parse(time.RFC3339Nano, string(match[1]))
	return at.UnixMilli(), err == nil
}

// at is the time of the line that begins at off, and whether it is exact.
// following is where the next line begins.
func (t *logReadTimes) at(off, following int64, line []byte) (int64, bool, error) {
	for t.i < len(t.entries) && t.entries[t.i].off < off {
		t.i++
	}
	exact := t.i < len(t.entries) && t.entries[t.i].off == off
	var ms int64
	switch stated, attempt := logReadAttemptMs(line); {
	case exact:
		ms = t.entries[t.i].ms
		t.prev = &logReadMark{off, ms}
	case attempt:
		ms = stated
		t.prev = &logReadMark{off, ms}
	default:
		if t.next == nil || off >= t.next.off {
			next, err := t.ahead(following)
			if err != nil {
				return 0, false, err
			}
			t.next = &next
		}
		ms = t.estimate(off)
	}
	ms = max(ms, t.last)
	t.last = ms
	return ms, exact, nil
}

// estimate spreads the lines between the known time before and after by
// their position.
func (t *logReadTimes) estimate(off int64) int64 {
	if t.prev == nil || t.next.off <= t.prev.off {
		return t.next.ms
	}
	share := float64(off-t.prev.off) / float64(t.next.off-t.prev.off)
	return t.prev.ms + int64(share*float64(t.next.ms-t.prev.ms))
}

// ahead finds the next line from from on whose time is known: one with an
// entry, an attempt line, or else the end of the file.
func (t *logReadTimes) ahead(from int64) (logReadMark, error) {
	lines := logReadLinesOf(t.log, from, t.end.off, logReadHead)
	j := t.i
	for {
		line, at, long, err := lines.next()
		if errors.Is(err, io.EOF) {
			return t.end, nil
		}
		if err != nil {
			return logReadMark{}, err
		}
		for j < len(t.entries) && t.entries[j].off < at {
			j++
		}
		if j < len(t.entries) && t.entries[j].off == at {
			return t.entries[j], nil
		}
		if ms, ok := logReadAttemptMs(line); ok && !long {
			return logReadMark{at, ms}, nil
		}
	}
}
