package main

import (
	"io"
	"math"
	"os"
	"sync"
	"time"
)

// The application log, section 6 of the specification. Every record goes
// through emit with an event of the registry. Secrets are hidden first, then
// texts are cut. The record goes to the journal and, once the process that holds
// the lock of the results folder has called open, to the files in folders.logs.
// Records are written at once, without waiting for the disk. Old files are
// removed by the goroutine of tick, never under the lock of the engine, and
// nothing here calls the engine or waits for it.

const (
	maxMessageChars  = 300
	maxTextChars     = 2000
	maxRecordBytes   = 16 << 10 // a whole line
	megabyte         = 1 << 20
	logTickEvery     = 10 * time.Second
	logRemoveEvery   = time.Hour
	foldWindow       = 10 * time.Minute
	logFolderMode    = 0750
	logFileMode      = 0640
	logTailBytes     = 64 << 10 // read from the end of a file for its last record
	previousFiles    = 3        // files searched for the last record
	maxSameName      = 1000     // files started in one millisecond
	maxRemovedPaths  = 5
	recordTimeLayout = "2006-01-02T15:04:05.000Z"
	logNameLayout    = "20060102T150405.000Z"
)

// events is the log of this process. It writes files only after open.
var events = newEventLog(os.Stderr)

// lastRecord says how the last stop went, from the last record of the newest
// file: clean, failed, unclean or none, and the time of that record.
type lastRecord struct {
	Stop string
	At   time.Time
}

// logHealth is what GET api/logs says about the log.
type logHealth struct {
	Writable bool      `json:"writable"`
	Error    string    `json:"error,omitempty"` // why it cannot be written
	Since    time.Time `json:"since"`           // since when it can or cannot
	Oldest   time.Time `json:"oldest"`          // the time of the oldest record
	Newest   time.Time `json:"newest"`          // and of the newest
}

type logState int

const (
	logNew logState = iota
	logOpen
	logClosed
)

// Lock order: recurring.files, then engine.mu, then eventLog.mu, then the lock
// of the feed. The log never calls the engine.
type eventLog struct {
	mu       sync.Mutex
	journal  io.Writer
	now      func() time.Time
	seen     func(record) // tests: every record, of every level, before folding
	feed     *eventFeed   // what sessions and hooks are told; it has a lock of its own, taken last
	openFile func(path string, flag int, perm os.FileMode) (logFile, error)
	every    time.Duration // how often its goroutine ticks; 0 starts none

	state    logState
	level    string
	limits   logLimits
	secrets  map[string]bool // every secret of the settings and of Claude's settings since the start
	hide     *scrubber       // the secrets for records
	names    *scrubber       // the same for run, step and schedule, without short values
	environ  func() []string // where the environment is read for secrets
	reread   bool            // every scrubber reads environ again
	env      []string        // the secret values of the environment as read last
	claudeAt string          // the size and time of Claude's settings when their secrets were read

	file    logFile
	path    string
	size    int64
	started time.Time // the time in the name of the file
	last    time.Time // of the newest record so far: time never goes back
	newest  time.Time // of the newest record in a file

	failed error     // why the files cannot be written; nil while they can
	since  time.Time // since when they can, or cannot
	missed int       // records only in the journal since failed

	folds       map[string]fold
	removeDue   bool
	nextRemoval time.Time
	ticker      *logTicker
	removing    sync.Mutex // one removal at a time, outside mu
}

func newEventLog(journal io.Writer) *eventLog {
	l := &eventLog{journal: journal, now: time.Now, feed: newEventFeed(), openFile: openLogFile, every: logTickEvery, level: "info", limits: logLimits{zone: time.UTC}, secrets: map[string]bool{}, environ: secretEnviron, reread: rereadEnviron, folds: map[string]fold{}}
	l.env = environmentSecrets(l.environ())
	l.rebuild()
	return l
}

// emit writes one record. It never fails and never waits for the engine.
func (l *eventLog) emit(d *eventDef, at where, message string, f fields) {
	l.emitDepth(3, d, at, message, f)
}

// emitFrom is emit for a function that writes records for its callers, such as
// transition: the record names the line skip frames above the caller of
// emitFrom, so 0 is the same as emit.
func (l *eventLog) emitFrom(skip int, d *eventDef, at where, message string, f fields) {
	l.emitDepth(3+skip, d, at, message, f)
}

// emitDepth writes a record whose src is depth frames above make.
func (l *eventLog) emitDepth(depth int, d *eventDef, at where, message string, f fields) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.record(l.make(d, at, message, f, depth))
}

// open starts writing files. The caller holds the lock of the results folder.
// It continues the newest file if it can and says how the last stop went.
func (l *eventLog) open(s *settings) lastRecord {
	found := l.readOutside()
	l.stopTicking()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.drop()
	l.apply(s, s.folder("logs"), found)
	now := l.now()
	l.state, l.failed, l.missed, l.since = logOpen, nil, 0, now
	l.removeDue, l.nextRemoval = true, now.Add(logRemoveEvery)
	previous := lastRecord{Stop: "none"}
	if err := os.MkdirAll(l.limits.folder, logFolderMode); err != nil {
		l.fail(err, 0)
	} else {
		entries, _ := listLogFiles(l.limits.folder)
		previous = previousStop(entries)
		if previous.At.After(l.last) {
			l.last = previous.At
		}
		l.newest = previous.At
		l.attach(entries, now)
	}
	l.startTicking()
	return previous
}

// configure applies changed settings at once: the level and file_mb count from
// the next record, keep_days and total_mb from the removal that it starts. A
// changed folder needs a restart.
func (l *eventLog) configure(s *settings) {
	found := l.readOutside()
	l.mu.Lock()
	defer l.mu.Unlock()
	folder := l.limits.folder
	if l.state == logNew {
		folder = s.folder("logs")
	}
	l.apply(s, folder, found)
	l.removeDue = true
	l.wake()
}

func (l *eventLog) apply(s *settings, folder string, found outsideSecrets) {
	zone := s.zone
	if zone == nil {
		zone = time.UTC
	}
	l.level = s.str("logs", "level")
	l.limits = logLimits{folder: folder, zone: zone, fileMax: megabytes(s.integer("logs", "file_mb")), keepDays: s.integer("logs", "keep_days"), totalMax: megabytes(s.integer("logs", "total_mb"))}
	l.env, l.claudeAt = found.env, found.claudeAt
	l.addSecrets(append(settingSecrets(s), found.claude...))
}

// megabytes is a size in MB as bytes. A size too large for that is the
// largest number of bytes, never a negative one.
func megabytes(mb int) int64 {
	if int64(mb) > math.MaxInt64/megabyte {
		return math.MaxInt64
	}
	return int64(mb) * megabyte
}

// close writes what was folded, then this last record, and closes the file. A
// second call does nothing. Without open the record goes to the journal only.
// A file removed since the last tick is replaced first, or the next start
// would not find the last record.
func (l *eventLog) close(d *eventDef, message string, f fields) {
	l.stopTicking()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.state == logClosed {
		return
	}
	if l.state == logOpen {
		if l.failed == nil {
			l.check()
		}
		l.flushFolds(l.now(), true)
	}
	l.record(l.make(d, where{}, message, f, 2))
	l.drop()
	l.state = logClosed
}
