package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"regexp"
	"sort"
	"sync"
	atomics "sync/atomic"
)

// The harness session that each line of a step log belongs to (decision D13).
// A step log is cut into pieces at its attempt lines and at the line that says
// the saved session was lost. Each piece has the id that the harness reported
// in it: a line before that report belongs to it as well. A piece that
// continues a session (resuming: true) keeps the id of the piece before it, as
// the saved session is the same one. A piece without an id takes the first one
// that the harness reports within logIDsReach bytes of its start.
//
// The pieces are found by their own scan of the log, not by the digest, so that
// a request which begins inside the log, or after a restart, knows the id of a
// line before its window.

const (
	logIDsLine  = 256 << 10 // a line above this is not read for an id; the harness's own header lines are far shorter
	logIDsReach = 512 << 10 // a harness says its id in its first lines: one that comes later than this into a piece is not looked for
	logIDsMost  = 512       // step logs remembered; an arbitrary one goes first
)

var logIDsAttempt = regexp.MustCompile(`^\[NightAgent\] attempt at \S+ \(resuming: (true|false)\)`)

var logIDsLost = []byte("[NightAgent] " + logDigestLost)

// logIDsPiece is a part of a step log with one session.
type logIDsPiece struct {
	Off      int64  // where its first line begins
	Attempt  int    // the attempt it belongs to, 0 before the first attempt line
	Resuming bool   // its attempt began by continuing a session
	ID       string // the session, "" when none is known
}

// logIDs are the pieces of a step log up to where it was scanned. A scan goes
// no further than a row needs: to the end of the piece of its line, or as far
// as the harness takes to say its id.
type logIDs struct {
	mu      sync.Mutex
	file    os.FileInfo
	scanned atomics.Int64 // every whole line before here is in pieces; read without mu by logIDsOf
	pieces  []logIDsPiece
}

var logIDsKept = struct {
	sync.Mutex
	logs map[string]*logIDs
}{logs: map[string]*logIDs{}}

// logIDsOf are the pieces of the step log at path, the same ones for every
// request: what one request scanned is not read again. A log that was made
// again is scanned from its start.
func logIDsOf(path string, f *logReadFile) *logIDs {
	logIDsKept.Lock()
	defer logIDsKept.Unlock()
	if ids, ok := logIDsKept.logs[path]; ok && os.SameFile(ids.file, f.info) && f.size() >= ids.scanned.Load() {
		return ids
	}
	if len(logIDsKept.logs) >= logIDsMost {
		for other := range logIDsKept.logs {
			delete(logIDsKept.logs, other)
			break
		}
	}
	ids := &logIDs{file: f.info}
	logIDsKept.logs[path] = ids
	return ids
}

// scan reads the whole lines from where the last scan ended, up to the size of
// f, until enough is known for the line at off: until the piece of the line is
// closed or has its id. Without off it reads to the end.
func (ids *logIDs) scan(f *logReadFile, off int64) error {
	if ids.scanned.Load() >= f.size() || off >= 0 && ids.known(off) {
		return nil
	}
	lines := logReadLinesOf(f, ids.scanned.Load(), f.size(), logIDsLine)
	for {
		line, at, long, err := lines.next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if !long {
			ids.line(line, at)
		}
		ids.scanned.Store(lines.offset)
		if off >= 0 && ids.known(off) {
			return nil
		}
	}
}

// known says whether the session of the line at off is settled by what was
// scanned: it is behind that line and the piece has an id or is closed.
func (ids *logIDs) known(off int64) bool {
	scanned := ids.scanned.Load()
	if scanned <= off {
		return false
	}
	n := sort.Search(len(ids.pieces), func(i int) bool { return ids.pieces[i].Off > off })
	if n < len(ids.pieces) {
		return true
	}
	if n == 0 {
		return false // only lines too long to read so far
	}
	last := ids.pieces[n-1]
	return last.ID != "" || scanned >= last.Off+logIDsReach
}

// session is the session of the line that begins at off, "" when none is
// known, reading the step log as far as that needs.
func (ids *logIDs) session(f *logReadFile, off int64) (string, error) {
	ids.mu.Lock()
	defer ids.mu.Unlock()
	if err := ids.scan(f, off); err != nil {
		return "", err
	}
	return ids.at(off), nil
}

// all are the pieces of the whole log.
func (ids *logIDs) all(f *logReadFile) ([]logIDsPiece, error) {
	ids.mu.Lock()
	defer ids.mu.Unlock()
	if err := ids.scan(f, -1); err != nil {
		return nil, err
	}
	return append([]logIDsPiece(nil), ids.pieces...), nil
}

// line takes one line into the pieces.
func (ids *logIDs) line(line []byte, at int64) {
	if len(ids.pieces) == 0 {
		ids.pieces = append(ids.pieces, logIDsPiece{})
	}
	last := &ids.pieces[len(ids.pieces)-1]
	switch match := logIDsAttempt.FindSubmatch(line); {
	case match != nil:
		resuming := string(match[1]) == "true"
		ids.begin(logIDsPiece{Off: at, Attempt: last.Attempt + 1, Resuming: resuming}, last.ID)
	case bytes.Equal(line, logIDsLost):
		ids.begin(logIDsPiece{Off: at, Attempt: last.Attempt}, "")
	case last.ID == "" && at-last.Off < logIDsReach && len(line) > 0 && line[0] == '{':
		last.ID = readHarnessLine(string(line)).session
	}
}

// begin opens a piece. One that continues a session starts with its id.
func (ids *logIDs) begin(piece logIDsPiece, before string) {
	if piece.Resuming {
		piece.ID = before
	}
	ids.pieces = append(ids.pieces, piece)
}

// at is the session of the line that begins at off, "" when none is known.
func (ids *logIDs) at(off int64) string {
	n := sort.Search(len(ids.pieces), func(i int) bool { return ids.pieces[i].Off > off })
	if n == 0 {
		return ""
	}
	return ids.pieces[n-1].ID
}
