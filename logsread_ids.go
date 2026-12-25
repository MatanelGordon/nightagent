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
	"time"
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
// a request which begins inside the log knows the id of a line before its
// window. After a restart a request behind a row reads only the window before
// that row (specification 7.2), and its scan begins there too: the piece that
// began before it takes the first id that the harness reports in the window,
// or else, while it is the last piece of the log, the session that run.json
// saved for the step.
//
// A range sends no row twice, so the rows of an attempt that has just begun,
// whose harness has not said its id yet, wait for the next request: Follow
// sends them once their session is known, or logIDsWait after the attempt
// began without one (logReadSession.waits).

const (
	logIDsLine  = 256 << 10        // a line above this is not read for an id; the harness's own header lines are far shorter
	logIDsReach = 512 << 10        // a harness says its id in its first lines: one that comes later than this into a piece is not looked for
	logIDsMost  = 512              // step logs remembered; an arbitrary one goes first
	logIDsWait  = 30 * time.Second // the rows of an attempt that began this long ago no longer wait for its harness to say its id
)

var logIDsAttempt = regexp.MustCompile(`^\[NightAgent\] attempt at \S+ \(resuming: (true|false)\)`)

var logIDsLost = []byte("[NightAgent] " + logDigestLost)

// logIDsPiece is a part of a step log with one session.
type logIDsPiece struct {
	Off      int64  // where its first line begins
	Attempt  int    // the attempt it belongs to, 0 before the first attempt line
	Resuming bool   // its attempt began by continuing a session
	ID       string // the session, "" when none is known
	Unknown  bool   // its id may be in lines that the scan did not read: it began before the scan, or continues one that did
	Began    int64  // the time its attempt line states, in Unix milliseconds; 0 when it is not known
}

// logIDs are the pieces of a step log up to where it was scanned. A scan goes
// no further than a row needs: to the end of the piece of its line, or as far
// as the harness takes to say its id. A scan that began inside the log goes to
// the end of an unknown piece without an id.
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

// logIDsFrom are the pieces of a step log from start on, for a request that
// reads only from there: the first one began before it.
func logIDsFrom(f *logReadFile, start int64) *logIDs {
	ids := &logIDs{file: f.info, pieces: []logIDsPiece{{Off: start, Unknown: true}}}
	ids.scanned.Store(start)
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

// observe keeps the ID scan beside a range's main read, without reading the
// same whole lines from disk again. Another reader may already be ahead.
func (ids *logIDs) observe(line []byte, at, end int64, long bool) {
	ids.mu.Lock()
	defer ids.mu.Unlock()
	if ids.scanned.Load() != at {
		return
	}
	if !long && len(line) <= logIDsLine {
		ids.line(line, at)
	}
	ids.scanned.Store(end)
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
	return last.ID != "" || !last.Unknown && scanned >= last.Off+logIDsReach
}

// session is the session of the line that begins at off, "" when none is
// known, reading the step log as far as that needs. saved is the session that
// run.json saved for the step.
func (ids *logIDs) session(f *logReadFile, off int64, saved string) (string, error) {
	ids.mu.Lock()
	defer ids.mu.Unlock()
	if err := ids.scan(f, off); err != nil {
		return "", err
	}
	return ids.at(off, saved), nil
}

// waits says whether the session of the line at off may still come: the line
// is in the last piece of the log, which has no id yet and began less than
// logIDsWait before now.
func (ids *logIDs) waits(f *logReadFile, off int64, saved string, now time.Time) (bool, error) {
	ids.mu.Lock()
	defer ids.mu.Unlock()
	if err := ids.scan(f, off); err != nil {
		return false, err
	}
	n := sort.Search(len(ids.pieces), func(i int) bool { return ids.pieces[i].Off > off })
	if n == 0 || n < len(ids.pieces) || ids.at(off, saved) != "" || ids.known(off) {
		return false, nil
	}
	since := now.UnixMilli() - ids.pieces[n-1].Began
	return ids.pieces[n-1].Began > 0 && since >= 0 && since < logIDsWait.Milliseconds(), nil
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
		began, _ := logReadAttemptMs(line)
		ids.begin(logIDsPiece{Off: at, Attempt: last.Attempt + 1, Resuming: resuming, Began: began}, *last)
	case bytes.Equal(line, logIDsLost):
		ids.begin(logIDsPiece{Off: at, Attempt: last.Attempt, Began: last.Began}, *last)
	case last.ID == "" && (last.Unknown || at-last.Off < logIDsReach) && len(line) > 0 && line[0] == '{':
		last.ID = readHarnessLine(string(line)).session
	}
}

// begin opens a piece. One that continues a session starts with the id of the
// piece before, and is unknown as long as that one is.
func (ids *logIDs) begin(piece logIDsPiece, before logIDsPiece) {
	if piece.Resuming {
		piece.ID, piece.Unknown = before.ID, before.Unknown && before.ID == ""
	}
	ids.pieces = append(ids.pieces, piece)
}

// at is the session of the line that begins at off, "" when none is known. An
// unknown piece without an id that is the last one of what was scanned, which
// is then the whole log, takes the session saved in run.json: it is that of the
// attempt that wrote the last line, and stays its id when the log goes on.
func (ids *logIDs) at(off int64, saved string) string {
	n := sort.Search(len(ids.pieces), func(i int) bool { return ids.pieces[i].Off > off })
	if n == 0 {
		return ""
	}
	piece := &ids.pieces[n-1]
	if piece.ID == "" && piece.Unknown && n == len(ids.pieces) {
		piece.ID = saved
	}
	return piece.ID
}
