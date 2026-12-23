package main

import (
	"errors"
	"io"
	"os"
	"sort"
	"sync"
)

// What the reader keeps of a step log from one request to the next, so that
// Follow, Continue and Load from read only what is new: where its attempts
// begin and when, its last line with the parts of its rows, the open tool
// calls, and where the next request behind the last row it sent goes on. It
// belongs to one file: a step log that was removed and made again starts over.

const (
	logReadMarksMost = 512 // step logs remembered; the one used longest ago goes first
	logReadKeptRows  = 64  // rows made and not sent that a request leaves for the next
)

// logReadMarks are the marks of one step log.
type logReadMarks struct {
	file     os.FileInfo
	scanned  int64         // every attempt line before here is in attempts
	attempts []logReadMark // where the attempt lines begin, and the time they state
	line     int64         // the last whole line read
	lineEnd  int64         // where the line after it begins
	parts    []int         // the parts of its rows, in their order
	calls    []logDigestKept
	resume   *logReadResume
	quiet    int64  // with the file as it was read whole, each of its lines is before this time; 0 unknown
	used     uint64 // when the marks were used last
}

// logReadResume is where a request behind the row sent ended: the next one
// with that row as its after sends the rows made and not sent, and goes on
// with the next line, as one read of the log would.
type logReadResume struct {
	sent    string // the ref of the last row sent
	secrets string // logReadSecretsKey when its rows were made
	end     int64  // where the next line begins
	rows    []logRow
	digest  logDigestState
	times   logReadTimesState
	ids     *logIDs // the sessions of the lines, nil when none was looked up
}

var logReadMarked = struct {
	sync.Mutex
	logs  map[string]logReadMarks
	clock uint64
}{logs: map[string]logReadMarks{}}

// logReadMarksOf are the marks of a step log, if they are of this file.
func logReadMarksOf(path string, info os.FileInfo) logReadMarks {
	logReadMarked.Lock()
	defer logReadMarked.Unlock()
	m, ok := logReadMarked.logs[path]
	if !ok || !os.SameFile(m.file, info) || info.Size() < m.lineEnd {
		return logReadMarks{line: -1}
	}
	logReadMarked.clock++
	m.used = logReadMarked.clock
	logReadMarked.logs[path] = m
	m.attempts = append([]logReadMark(nil), m.attempts...)
	return m
}

// keep stores the marks for the next request.
func (m logReadMarks) keep(path string, info os.FileInfo) {
	m.file = info
	logReadMarked.Lock()
	defer logReadMarked.Unlock()
	if _, known := logReadMarked.logs[path]; !known && len(logReadMarked.logs) >= logReadMarksMost {
		oldest, first := "", true
		for other, marks := range logReadMarked.logs {
			if first || marks.used < logReadMarked.logs[oldest].used {
				oldest, first = other, false
			}
		}
		delete(logReadMarked.logs, oldest)
	}
	logReadMarked.clock++
	m.used = logReadMarked.clock
	logReadMarked.logs[path] = m
}

// quietBefore says whether the step log, as it was when it was last read
// whole, has no line at or after from.
func (m *logReadMarks) quietBefore(info os.FileInfo, from int64) bool {
	return m.file != nil && m.quiet > 0 && m.quiet <= from && info.Size() == m.file.Size() && info.ModTime().Equal(m.file.ModTime())
}

// attemptsBefore counts the attempt lines before from. What the marks do not
// know yet is read and kept.
func (m *logReadMarks) attemptsBefore(f *logReadFile, from int64) (int, error) {
	if m.scanned < from {
		lines := logReadLinesOf(f, m.scanned, from, logReadHead)
		for {
			line, at, long, err := lines.next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return 0, err
			}
			if !long && logReadAttemptTime.Match(line) {
				ms, _ := logReadAttemptMs(line) // 0 when its time cannot be read
				m.attempts = append(m.attempts, logReadMark{at, ms})
			}
		}
		m.scanned = from
	}
	return sort.Search(len(m.attempts), func(i int) bool { return m.attempts[i].off >= from }), nil
}

// attemptBefore is the last attempt line before from, or nil.
func (m *logReadMarks) attemptBefore(from int64) *logReadMark {
	n := sort.Search(len(m.attempts), func(i int) bool { return m.attempts[i].off >= from })
	if n == 0 {
		return nil
	}
	attempt := m.attempts[n-1]
	return &attempt
}

// saw notes a line that was read: an attempt line, and the last line read.
// Attempt lines are known only without a gap: a part read after a restart
// from a window far behind what the marks know leaves them as they are.
func (m *logReadMarks) saw(at, end int64, line []byte, parts []logDigestPart) {
	if at == m.scanned {
		if logReadAttemptTime.Match(line) {
			ms, _ := logReadAttemptMs(line)
			m.attempts = append(m.attempts, logReadMark{at, ms})
		}
		m.scanned = end
	}
	m.line, m.lineEnd, m.parts = at, end, make([]int, 0, len(parts))
	for _, part := range parts {
		m.parts = append(m.parts, part.part)
	}
}
