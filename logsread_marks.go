package main

import (
	"errors"
	"io"
	"os"
	"sort"
	"sync"
)

// What the reader keeps of a step log from one request to the next, so that
// Follow reads only what is new: where its attempts begin, and its last line
// with the parts of its rows. It belongs to one file: a step log that was
// removed and made again starts over.

const logReadMarksMost = 512 // step logs remembered

// logReadMarks are the marks of one step log.
type logReadMarks struct {
	file     os.FileInfo
	scanned  int64   // every attempt line before here is in attempts
	attempts []int64 // where the attempt lines begin
	line     int64   // the last whole line read
	lineEnd  int64   // where the line after it begins
	parts    []int   // the parts of its rows, in their order
}

var logReadMarked = struct {
	sync.Mutex
	logs map[string]logReadMarks
}{logs: map[string]logReadMarks{}}

// logReadMarksOf are the marks of a step log, if they are of this file.
func logReadMarksOf(path string, info os.FileInfo) logReadMarks {
	logReadMarked.Lock()
	defer logReadMarked.Unlock()
	m, ok := logReadMarked.logs[path]
	if !ok || !os.SameFile(m.file, info) || info.Size() < m.lineEnd {
		return logReadMarks{line: -1}
	}
	m.attempts = append([]int64(nil), m.attempts...)
	return m
}

// keep stores the marks for the next request.
func (m logReadMarks) keep(path string, info os.FileInfo) {
	m.file = info
	logReadMarked.Lock()
	defer logReadMarked.Unlock()
	if _, known := logReadMarked.logs[path]; !known && len(logReadMarked.logs) >= logReadMarksMost {
		for other := range logReadMarked.logs {
			delete(logReadMarked.logs, other)
			break
		}
	}
	logReadMarked.logs[path] = m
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
				m.attempts = append(m.attempts, at)
			}
		}
		m.scanned = from
	}
	return sort.Search(len(m.attempts), func(i int) bool { return m.attempts[i] >= from }), nil
}

// saw notes a line that was digested: an attempt line, and the last line read.
func (m *logReadMarks) saw(at, end int64, line []byte, parts []logDigestPart) {
	if at >= m.scanned {
		if logReadAttemptTime.Match(line) {
			m.attempts = append(m.attempts, at)
		}
		m.scanned = end
	}
	m.line, m.lineEnd, m.parts = at, end, make([]int, 0, len(parts))
	for _, part := range parts {
		m.parts = append(m.parts, part.part)
	}
}
