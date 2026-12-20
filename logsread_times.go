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
	before  *logReadMark // the last entry before start
	floor   int64        // the time of the last entry passed, below which a later entry is raised
}

// logReadTimesState is where the times of a step log stand after a line, so
// that a later request goes on behind it with the same times.
type logReadTimesState struct {
	prev  *logReadMark
	last  int64
	floor int64
}

func (t *logReadTimes) state() logReadTimesState {
	st := logReadTimesState{last: t.last, floor: t.floor}
	if t.prev != nil {
		prev := *t.prev
		st.prev = &prev
	}
	return st
}

// goOn sets the times as they stood after the line before.
func (t *logReadTimes) goOn(st logReadTimesState) {
	t.last = st.last
	if st.prev != nil {
		prev := *st.prev
		t.prev = &prev
	}
}

// logReadTimesOf reads the entries of a .times file from the first one at or
// behind start. A file that is missing or damaged has fewer. floor is the time
// of the last entry before start, when it is known: an entry below it is
// raised to it, as a clock that went back is.
func logReadTimesOf(path string, log *logReadFile, start, floor int64) (*logReadTimes, error) {
	t := &logReadTimes{log: log, end: logReadMark{off: log.size(), ms: log.info.ModTime().UnixMilli()}, floor: floor}
	f, err := logReadOpen(path)
	if logReadMissing(err) || logReadLocked(err) {
		return t, nil // estimated times
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	from, err := logReadSeek(f, f.size(), func(head []byte) bool {
		first, _, _ := bytes.Cut(head, []byte("\n")) // the head holds the lines after it too
		mark, ok := logReadTimesLine(first)
		return ok && mark.off < start
	})
	if err != nil {
		return nil, err
	}
	lines := logReadLinesOf(f, from, f.size(), logReadHead)
	lastOff := int64(-1)
	for {
		line, _, long, err := lines.next()
		if errors.Is(err, io.EOF) {
			return t, nil
		}
		if err != nil {
			return nil, err
		}
		mark, ok := logReadTimesLine(line)
		if long || !ok || mark.off >= t.end.off || mark.off <= lastOff {
			continue
		}
		mark.ms = max(mark.ms, floor) // a clock that went back
		floor, lastOff = mark.ms, mark.off
		if mark.off < start {
			before := mark
			t.before, t.floor = &before, mark.ms
			continue
		}
		t.entries = append(t.entries, mark)
	}
}

// seed starts the times of a part that begins inside the log at the last line
// before it whose time is known: an entry, or an attempt line. One read of the
// log spreads the lines after it from there, so this part does too.
func (t *logReadTimes) seed(attempt *logReadMark) {
	known := t.before
	if attempt != nil && attempt.ms > 0 && (known == nil || attempt.off > known.off) {
		known = attempt
	}
	if known != nil {
		prev := *known
		t.prev, t.last = &prev, max(prev.ms, t.floor)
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
		t.floor = t.entries[t.i].ms
		t.i++
	}
	exact := t.i < len(t.entries) && t.entries[t.i].off == off
	if exact {
		t.floor = t.entries[t.i].ms
	}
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
