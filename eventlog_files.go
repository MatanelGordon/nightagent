package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"syscall"
	"time"
)

// The files of the folder: their names, writing and rotation, and how a start
// continues the newest one.

// logFile is an open log file. Tests put a writer in between that fails.
type logFile interface {
	io.Writer
	io.ReaderAt
	io.Closer
	Stat() (os.FileInfo, error)
	Truncate(size int64) error
}

// openLogFile opens a log file without following a link.
func openLogFile(path string, flag int, perm os.FileMode) (logFile, error) {
	f, err := os.OpenFile(path, flag|syscall.O_NOFOLLOW, perm)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// logLimits are the settings that the files follow.
type logLimits struct {
	folder   string
	zone     *time.Location
	fileMax  int64
	keepDays int
	totalMax int64
}

// write puts a line into the current file. A new one starts when the current
// one has reached file_mb or is from another day.
func (l *eventLog) write(at time.Time, line []byte) error {
	if l.file != nil && (l.size >= l.limits.fileMax || !l.sameDay(l.started, at)) {
		l.drop()
	}
	if l.file == nil {
		if err := l.create(at); err != nil {
			return err
		}
	}
	n, err := l.file.Write(line)
	l.size += int64(n)
	if err == nil {
		l.newest = at
	}
	return err
}

// create starts a file named after the time of its first record, with -2, -3
// … when that name is taken.
func (l *eventLog) create(at time.Time) error {
	if err := os.MkdirAll(l.limits.folder, logFolderMode); err != nil {
		return err
	}
	for seq := 1; ; seq++ {
		path := filepath.Join(l.limits.folder, logFileName(at, seq))
		f, err := l.openFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL|os.O_APPEND, logFileMode)
		if errors.Is(err, fs.ErrExist) && seq < maxSameName {
			continue
		}
		if err != nil {
			return err
		}
		l.file, l.path, l.size, l.started = f, path, 0, at
		l.removeDue = true
		l.wake()
		return nil
	}
}

// attach continues the newest file if it is a file from today, below file_mb
// and writable, after it cut off half a line that a crash left. Otherwise the
// next record starts a new file (section 6.5). A half line that cannot be cut
// off stays in that file, where the reader counts it as damaged; that is no
// log.write_failed, because the log can be written and nothing is missed.
func (l *eventLog) attach(entries []logEntry, now time.Time) {
	if len(entries) == 0 {
		return
	}
	newest := entries[len(entries)-1]
	if !newest.regular || newest.size >= l.limits.fileMax || !l.sameDay(newest.at, now) {
		return
	}
	f, err := l.openFile(newest.path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return
	}
	size, err := cutHalfLine(f)
	if err != nil {
		f.Close()
		return
	}
	l.file, l.path, l.size, l.started = f, newest.path, size, newest.at
}

// check drops the file when it is no longer the one with its name, because it
// or its folder was removed. The next record starts a new one.
func (l *eventLog) check() {
	if l.file == nil {
		return
	}
	named, err := os.Lstat(l.path)
	if err != nil {
		l.drop()
		return
	}
	mine, err := l.file.Stat()
	if err != nil || !os.SameFile(named, mine) {
		l.drop()
	}
}

func (l *eventLog) drop() {
	if l.file != nil {
		l.file.Close()
	}
	l.file, l.path, l.size = nil, "", 0
}

func (l *eventLog) sameDay(a, b time.Time) bool {
	ay, am, ad := a.In(l.limits.zone).Date()
	by, bm, bd := b.In(l.limits.zone).Date()
	return ay == by && am == bm && ad == bd
}

var logName = regexp.MustCompile(`^nightagent-(\d{8}T\d{6}\.\d{3}Z)(?:-(\d+))?\.jsonl$`)

// logEntry is a file of the folder whose name is that of a log file. Only a
// regular one is a log file; others are reported when they cannot be removed.
type logEntry struct {
	name, path string
	at         time.Time // the time in the name
	seq        int       // 1, or the number after the time
	size       int64
	regular    bool
}

// logFileName is the name of a file whose first record has this time.
func logFileName(at time.Time, seq int) string {
	suffix := ""
	if seq > 1 {
		suffix = "-" + strconv.Itoa(seq)
	}
	return "nightagent-" + at.UTC().Format(logNameLayout) + suffix + ".jsonl"
}

// listLogFiles returns the entries of the folder with the name of a log file,
// oldest first by the time in their name.
func listLogFiles(folder string) ([]logEntry, error) {
	items, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	var entries []logEntry
	for _, item := range items {
		parts := logName.FindStringSubmatch(item.Name())
		if parts == nil {
			continue
		}
		at, err := time.Parse(logNameLayout, parts[1])
		if err != nil {
			continue
		}
		seq := 1
		if parts[2] != "" {
			if seq, err = strconv.Atoi(parts[2]); err != nil {
				continue
			}
		}
		info, err := item.Info()
		if err != nil {
			continue // removed meanwhile
		}
		entries = append(entries, logEntry{name: item.Name(), path: filepath.Join(folder, item.Name()), at: at, seq: seq, size: info.Size(), regular: info.Mode().IsRegular()})
	}
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].at.Equal(entries[j].at) {
			return entries[i].at.Before(entries[j].at)
		}
		return entries[i].seq < entries[j].seq
	})
	return entries, nil
}

// previousStop reads how the last stop went from the newest record of the
// newest files: service.stopped is clean, service.failed is failed, and
// anything else, or files without a record, is unclean. No file is none.
func previousStop(entries []logEntry) lastRecord {
	tried := 0
	for i := len(entries) - 1; i >= 0 && tried < previousFiles; i-- {
		if !entries[i].regular {
			continue
		}
		tried++
		if event, at, ok := newestRecord(entries[i].path); ok {
			switch event {
			case serviceStopped.Name:
				return lastRecord{Stop: "clean", At: at}
			case serviceFailed.Name:
				return lastRecord{Stop: "failed", At: at}
			}
			return lastRecord{Stop: "unclean", At: at}
		}
	}
	if tried == 0 {
		return lastRecord{Stop: "none"}
	}
	return lastRecord{Stop: "unclean"}
}

// newestRecord is the event and time of the last whole record of a file.
func newestRecord(path string) (string, time.Time, bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", time.Time{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", time.Time{}, false
	}
	start := max(0, info.Size()-logTailBytes)
	tail := make([]byte, info.Size()-start)
	if _, err = f.ReadAt(tail, start); err != nil && !errors.Is(err, io.EOF) {
		return "", time.Time{}, false
	}
	lines := bytes.Split(tail, []byte("\n"))
	for i := len(lines) - 2; i >= 0; i-- { // the last part is empty or half a line
		var r struct {
			Time  time.Time `json:"time"`
			Event string    `json:"event"`
		}
		if json.Unmarshal(lines[i], &r) == nil && r.Event != "" {
			return r.Event, r.Time, true
		}
	}
	return "", time.Time{}, false
}

// cutHalfLine cuts off what follows the last whole line of a file, and returns
// the size that is left.
func cutHalfLine(f logFile) (int64, error) {
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	size := info.Size()
	end, err := wholeLines(f, size)
	if err != nil || end == size {
		return end, err
	}
	return end, f.Truncate(end)
}

// wholeLines is the length of the whole lines at the start of a file.
func wholeLines(r io.ReaderAt, size int64) (int64, error) {
	chunk := make([]byte, 4096)
	for at := size; at > 0; {
		n := min(int64(len(chunk)), at)
		if _, err := r.ReadAt(chunk[:n], at-n); err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if i := bytes.LastIndexByte(chunk[:n], '\n'); i >= 0 {
			return at - n + int64(i) + 1, nil
		}
		at -= n
	}
	return 0, nil
}
