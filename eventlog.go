package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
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

// fold counts the repeats of a record of a folding event that was written at first.
type fold struct {
	first        time.Time
	repeats      int
	since, until time.Time
	latest       record
}

// logTicker is the goroutine that calls tick.
type logTicker struct {
	stop, done, wake chan struct{}
}

// Lock order: recurring.files, then engine.mu, then eventLog.mu. The log never
// calls the engine.
type eventLog struct {
	mu       sync.Mutex
	journal  io.Writer
	now      func() time.Time
	seen     func(record) // tests: every record, of every level, before folding
	openFile func(path string, flag int, perm os.FileMode) (logFile, error)
	every    time.Duration // how often its goroutine ticks; 0 starts none

	state   logState
	level   string
	limits  logLimits
	secrets map[string]bool // every secret of the settings since the start
	hide    *scrubber       // the secrets for records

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
	return &eventLog{journal: journal, now: time.Now, openFile: openLogFile, every: logTickEvery, level: "info", limits: logLimits{zone: time.UTC}, secrets: map[string]bool{}, hide: newScrubber(environmentSecrets()), folds: map[string]fold{}}
}

// emit writes one record. It never fails and never waits for the engine.
func (l *eventLog) emit(d *eventDef, at where, message string, f fields) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.record(l.make(d, at, message, f, 2))
}

// open starts writing files. The caller holds the lock of the results folder.
// It continues the newest file if it can and says how the last stop went.
func (l *eventLog) open(s *settings) lastRecord {
	claude := claudeSecrets()
	l.stopTicking()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.drop()
	l.apply(s, s.folder("logs"), claude)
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
	claude := claudeSecrets()
	l.mu.Lock()
	defer l.mu.Unlock()
	folder := l.limits.folder
	if l.state == logNew {
		folder = s.folder("logs")
	}
	l.apply(s, folder, claude)
	l.removeDue = true
	l.wake()
}

func (l *eventLog) apply(s *settings, folder string, claude []string) {
	zone := s.zone
	if zone == nil {
		zone = time.UTC
	}
	l.level = s.str("logs", "level")
	l.limits = logLimits{folder: folder, zone: zone, fileMax: int64(s.integer("logs", "file_mb")) * megabyte, keepDays: s.integer("logs", "keep_days"), totalMax: int64(s.integer("logs", "total_mb")) * megabyte}
	for _, secret := range append(settingSecrets(s), claude...) {
		l.secrets[secret] = true
	}
	l.hide = newScrubber(append(l.secretValues(), environmentSecrets()...))
}

func (l *eventLog) secretValues() []string {
	values := make([]string, 0, len(l.secrets))
	for secret := range l.secrets {
		values = append(values, secret)
	}
	return values
}

// tick is called every 10 seconds: are folded records due, is the file still
// the one with its name, can a failed log be written again, and is it time to
// remove old files. The removal runs after mu is given back.
func (l *eventLog) tick(now time.Time) {
	l.mu.Lock()
	if l.state != logOpen {
		l.mu.Unlock()
		return
	}
	l.flushFolds(now, false)
	if l.failed != nil {
		l.retry(now)
	} else {
		l.check()
	}
	due := l.removeDue || !now.Before(l.nextRemoval)
	if due {
		l.removeDue, l.nextRemoval = false, now.Add(logRemoveEvery)
	}
	plan := removal{limits: l.limits, current: l.path}
	l.mu.Unlock()
	if due {
		l.remove(plan, now)
	}
}

// close writes what was folded, then this last record, and closes the file. A
// second call does nothing. Without open the record goes to the journal only.
func (l *eventLog) close(d *eventDef, message string, f fields) {
	l.stopTicking()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.state == logClosed {
		return
	}
	if l.state == logOpen {
		l.flushFolds(l.now(), true)
	}
	l.record(l.make(d, where{}, message, f, 2))
	l.drop()
	l.state = logClosed
}

// scrubber returns a new scrubber with the current and all earlier secrets.
func (l *eventLog) scrubber() *scrubber {
	l.mu.Lock()
	values := l.secretValues()
	l.mu.Unlock()
	return newScrubber(append(values, environmentSecrets()...))
}

// health says whether the files can be written, since when, and which times
// they hold.
func (l *eventLog) health() logHealth {
	l.mu.Lock()
	h := logHealth{Writable: l.failed == nil, Since: l.since, Newest: l.newest}
	if l.failed != nil {
		h.Error = l.failed.Error()
	}
	folder := l.limits.folder
	l.mu.Unlock()
	entries, _ := listLogFiles(folder)
	for _, e := range entries {
		if e.regular {
			h.Oldest = e.at
			break
		}
	}
	return h
}

// make builds a record: its time, where it was written, and secrets hidden
// before texts are cut. depth counts the frames above make to the caller of
// the log. The caller holds mu.
func (l *eventLog) make(d *eventDef, at where, message string, f fields, depth int) record {
	r := record{
		Time: l.stamp(l.now()), Level: d.Level, Event: d.Name,
		Run: l.text(at.Run, maxMessageChars), Step: l.text(at.Step, maxMessageChars), Schedule: l.text(at.Schedule, maxMessageChars),
		Message: cutText(strings.Join(strings.Fields(oneLine(l.hide.fresh().text(message))), " "), maxMessageChars),
		Data:    l.data(f), def: d,
	}
	if _, file, line, ok := runtime.Caller(depth); ok {
		r.Src = filepath.Base(file) + ":" + strconv.Itoa(line)
	}
	return r
}

// stamp is the time of a record: UTC in milliseconds, never before the one before.
func (l *eventLog) stamp(at time.Time) time.Time {
	t := at.UTC().Truncate(time.Millisecond)
	if t.Before(l.last) {
		t = l.last
	}
	l.last = t
	return t
}

// text hides the secrets of a text, then cuts it.
func (l *eventLog) text(value string, limit int) string {
	if value == "" {
		return ""
	}
	return cutText(l.hide.fresh().text(value), limit)
}

// data are the fields with their texts hidden and cut. Values of other kinds
// keep their type for seen; the file gets them through deep.
func (l *eventLog) data(f fields) fields {
	if len(f) == 0 {
		return nil
	}
	data := make(fields, len(f))
	for key, value := range f {
		switch v := value.(type) {
		case string:
			data[key] = l.text(v, maxTextChars)
		case error:
			data[key] = l.text(v.Error(), maxTextChars)
		case []string:
			texts := make([]string, len(v))
			for i, item := range v {
				texts[i] = l.text(item, maxTextChars)
			}
			data[key] = texts
		default:
			data[key] = value
		}
	}
	return data
}

// deep is a value as the file gets it: lists, maps and structures as JSON
// values, with every text in them hidden and cut.
func (l *eventLog) deep(value any) any {
	switch value.(type) {
	case nil, string, []string, bool, int, int32, int64, uint, uint32, uint64, float32, float64, time.Time:
		return value
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return l.text(fmt.Sprint(value), maxTextChars)
	}
	var tree any
	if err = json.Unmarshal(raw, &tree); err != nil {
		return l.text(string(raw), maxTextChars)
	}
	return l.walk(tree)
}

func (l *eventLog) walk(value any) any {
	switch v := value.(type) {
	case string:
		return l.text(v, maxTextChars)
	case []any:
		items := make([]any, len(v))
		for i, item := range v {
			items[i] = l.walk(item)
		}
		return items
	case map[string]any:
		items := make(map[string]any, len(v))
		for key, item := range v {
			items[key] = l.walk(item)
		}
		return items
	}
	return value
}

// record sends a made record on: to seen, then, if its level is wanted and it
// does not repeat an earlier one, to the journal and the file.
func (l *eventLog) record(r record) {
	if l.seen != nil {
		l.seen(r)
	}
	if !l.wanted(r) || r.def.Folds && l.state == logOpen && l.folded(r) {
		return
	}
	l.put(r)
}

// wanted reports whether the level lets a record through. A stop must always
// be readable, and so must a gap in the files, so service.* and log.write_*
// are written at every level.
func (l *eventLog) wanted(r record) bool {
	return strings.HasPrefix(r.Event, "service.") || strings.HasPrefix(r.Event, "log.write_") || slices.Index(logLevels, r.Level) <= slices.Index(logLevels, l.level)
}

// put writes a record to the journal, and to the file while it can.
func (l *eventLog) put(r record) {
	line, data := l.encode(r)
	l.toJournal(r, data)
	if l.state != logOpen {
		return
	}
	if l.failed != nil {
		l.missed++
		return
	}
	if err := l.write(r.Time, line); err != nil {
		l.fail(err, 1)
	}
}

func (l *eventLog) toJournal(r record, data fields) {
	shown := r
	shown.Data = data
	fmt.Fprintln(l.journal, journalLine(shown))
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
// next record starts a new file.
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

// fail turns to the journal alone, with one log.write_failed, until tick finds
// that the files can be written again. missed counts the record that failed.
func (l *eventLog) fail(err error, missed int) {
	file := l.path
	if file == "" {
		file = l.limits.folder
	}
	l.drop()
	r := l.make(logWriteFailed, where{}, "The log cannot be written, so records go to the system journal only: "+err.Error(), fields{"file": file, "err": err}, 2)
	l.failed, l.since, l.missed = err, r.Time, missed
	if l.seen != nil {
		l.seen(r)
	}
	_, data := l.encode(r)
	l.toJournal(r, data)
}

// retry writes log.write_resumed, which says how many records the files
// missed. If that works, the files are written again.
func (l *eventLog) retry(now time.Time) {
	l.drop()
	if err := os.MkdirAll(l.limits.folder, logFolderMode); err != nil {
		return
	}
	entries, _ := listLogFiles(l.limits.folder)
	l.attach(entries, now)
	r := l.make(logWriteResumed, where{}, fmt.Sprintf("The log can be written again; %d records are only in the system journal", l.missed), fields{"missed": l.missed, "since_at": l.since, "err": l.failed}, 2)
	line, data := l.encode(r)
	if err := l.write(r.Time, line); err != nil {
		l.drop()
		return
	}
	l.failed, l.since, l.missed = nil, r.Time, 0
	if l.seen != nil {
		l.seen(r)
	}
	l.toJournal(r, data)
}

func (l *eventLog) sameDay(a, b time.Time) bool {
	ay, am, ad := a.In(l.limits.zone).Date()
	by, bm, bd := b.In(l.limits.zone).Date()
	return ay == by && am == bm && ad == bd
}

// folded counts a record of a folding event that repeats one written within
// ten minutes, instead of writing it.
func (l *eventLog) folded(r record) bool {
	key := r.def.foldKey(where{r.Run, r.Step, r.Schedule}, r.Data)
	f, ok := l.folds[key]
	if ok && r.Time.Sub(f.first) < foldWindow {
		since := f.since
		if f.repeats == 0 {
			since = r.Time
		}
		l.folds[key] = fold{first: f.first, repeats: f.repeats + 1, since: since, until: r.Time, latest: r}
		return true
	}
	if ok {
		l.unfold(key, f)
	}
	l.folds[key] = fold{first: r.Time}
	return false
}

// flushFolds writes the repeats of the folds whose ten minutes are over, or of
// all of them.
func (l *eventLog) flushFolds(now time.Time, all bool) {
	keys := make([]string, 0, len(l.folds))
	for key, f := range l.folds {
		if all || now.Sub(f.first) >= foldWindow {
			keys = append(keys, key)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return l.folds[keys[i]].first.Before(l.folds[keys[j]].first) })
	for _, key := range keys {
		l.unfold(key, l.folds[key])
	}
}

// unfold ends a fold with one record of the latest fields and the number of
// repeats, if there were any.
func (l *eventLog) unfold(key string, f fold) {
	delete(l.folds, key)
	if f.repeats == 0 {
		return
	}
	summary := f.latest
	summary.Time, summary.Repeats, summary.Since, summary.Until = l.stamp(l.now()), f.repeats, f.since, f.until
	l.put(summary)
}

// encode is the line of a record in the file, below 16 KB: while it is too
// long, the longest field is cut to half. data are the fields as written.
func (l *eventLog) encode(r record) ([]byte, fields) {
	data := make(fields, len(r.Data))
	for key, value := range r.Data {
		data[key] = l.deep(value)
	}
	line := encodeRecord(r, data)
	for len(line) > maxRecordBytes {
		key, text := longestField(data)
		if key == "" {
			break
		}
		data[key] = cutText(text, utf8.RuneCountInString(text)/2)
		line = encodeRecord(r, data)
	}
	return line, data
}

// longestField is the field with the longest JSON, as a text.
func longestField(data fields) (string, string) {
	best, text, size := "", "", 0
	for key, value := range data {
		encoded := recordJSON(value)
		if len(encoded) > size {
			best, size = key, len(encoded)
			if s, ok := value.(string); ok {
				text = s
			} else {
				text = encoded
			}
		}
	}
	if size <= len(`""`) {
		return "", ""
	}
	return best, text
}

// encodeRecord writes the keys in the order of section 6.1 of the
// specification, and the fields in the order of the registry.
func encodeRecord(r record, data fields) []byte {
	var b bytes.Buffer
	b.WriteString(`{"time":` + recordJSON(r.Time) + `,"level":` + recordJSON(r.Level) + `,"event":` + recordJSON(r.Event))
	for _, part := range [][2]string{{"run", r.Run}, {"step", r.Step}, {"schedule", r.Schedule}} {
		if part[1] != "" {
			b.WriteString(`,"` + part[0] + `":` + recordJSON(part[1]))
		}
	}
	b.WriteString(`,"message":` + recordJSON(r.Message) + `,"src":` + recordJSON(r.Src))
	if len(data) > 0 {
		b.WriteString(`,"data":{`)
		for i, key := range dataKeys(r.def, data) {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(recordJSON(key) + ":" + recordJSON(data[key]))
		}
		b.WriteByte('}')
	}
	if r.Repeats > 0 {
		b.WriteString(`,"repeats":` + strconv.Itoa(r.Repeats) + `,"since":` + recordJSON(r.Since) + `,"until":` + recordJSON(r.Until))
	}
	b.WriteString("}\n")
	return b.Bytes()
}

// recordJSON is a value as JSON, without escaping HTML. A time is UTC in
// milliseconds.
func recordJSON(value any) string {
	if at, ok := value.(time.Time); ok {
		value = at.UTC().Format(recordTimeLayout)
	}
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return recordJSON(fmt.Sprint(value))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// dataKeys are the fields of a record in the order of the registry, then the
// others in the order of their names.
func dataKeys(d *eventDef, data fields) []string {
	keys := make([]string, 0, len(data))
	if d != nil {
		for _, f := range d.Fields {
			if _, ok := data[f.Name]; ok {
				keys = append(keys, f.Name)
			}
		}
	}
	var others []string
	for key := range data {
		if !slices.Contains(keys, key) {
			others = append(others, key)
		}
	}
	sort.Strings(others)
	return append(keys, others...)
}

var plainValue = regexp.MustCompile(`^[^\s"=]+$`)

// journalLine is a record as one readable line, as section 6.6 shows it.
func journalLine(r record) string {
	words := []string{strings.ToUpper(r.Level), r.Event}
	for _, part := range [][2]string{{"run", r.Run}, {"step", r.Step}, {"schedule", r.Schedule}} {
		if part[1] != "" {
			words = append(words, part[0]+"="+journalValue(part[1]))
		}
	}
	words = append(words, r.Message)
	for i, key := range dataKeys(r.def, r.Data) {
		if i == 0 {
			words = append(words, "·")
		}
		words = append(words, key+"="+journalValue(r.Data[key]))
	}
	if r.Repeats > 0 {
		words = append(words, "repeats="+strconv.Itoa(r.Repeats), "since="+journalValue(r.Since), "until="+journalValue(r.Until))
	}
	return strings.Join(words, " ")
}

func journalValue(value any) string {
	var text string
	switch v := value.(type) {
	case string, error, nil:
		text = fieldText(v)
	case time.Time:
		text = v.UTC().Format(time.RFC3339Nano)
	case int, int64, float64, bool:
		text = fmt.Sprint(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			b = []byte(fmt.Sprint(v))
		}
		text = string(b)
	}
	if plainValue.MatchString(text) {
		return text
	}
	return strconv.Quote(text)
}

// The files of the folder.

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

// removal is what one round of removing old files needs, taken under mu.
type removal struct {
	limits  logLimits
	current string
}

// oldFile is a file that a round removes, and why.
type oldFile struct {
	entry   logEntry
	because string
}

// remove removes files older than keep_days by the time in their name, then
// the oldest until all together are at most total_mb. Never the file in use.
// It runs outside mu and writes one log.removed and one log.remove_failed.
func (l *eventLog) remove(p removal, now time.Time) {
	if !l.removing.TryLock() {
		return
	}
	defer l.removing.Unlock()
	entries, err := listLogFiles(p.limits.folder)
	if err != nil {
		return // a folder that is missing has nothing to remove
	}
	var removed, failed []oldFile
	var size int64
	var firstErr error
	for _, old := range chooseOld(entries, p, now) {
		err := os.Remove(old.entry.path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, old)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed = append(removed, old)
		size += old.entry.size
	}
	if len(removed) > 0 {
		l.note(logRemoved, fmt.Sprintf("Removed %d old log files", len(removed)), fields{"kind": "records", "files": len(removed), "bytes": size, "because": causes(removed)})
	}
	if len(failed) > 0 {
		paths := make([]string, 0, maxRemovedPaths)
		for _, old := range failed[:min(len(failed), maxRemovedPaths)] {
			paths = append(paths, old.entry.path)
		}
		l.note(logRemoveFailed, fmt.Sprintf("%d old log files could not be removed", len(failed)), fields{"kind": "records", "files": len(failed), "paths": paths, "err": firstErr})
	}
}

// chooseOld picks the files of a round of removal, oldest first.
func chooseOld(entries []logEntry, p removal, now time.Time) []oldFile {
	maxAge := time.Duration(p.limits.keepDays) * 24 * time.Hour
	var chosen []oldFile
	var kept []logEntry
	total := int64(0)
	for _, e := range entries {
		switch {
		case e.path == p.current:
			total += e.size
		case p.limits.keepDays > 0 && now.Sub(e.at) > maxAge:
			chosen = append(chosen, oldFile{e, "age"})
		case e.regular:
			total += e.size
			kept = append(kept, e)
		}
	}
	for _, e := range kept {
		if total <= p.limits.totalMax {
			break
		}
		chosen = append(chosen, oldFile{e, "size"})
		total -= e.size
	}
	return chosen
}

// causes are the reasons of a round: age, size, or both as "age, size".
func causes(removed []oldFile) string {
	var found []string
	for _, because := range []string{"age", "size"} {
		if slices.ContainsFunc(removed, func(old oldFile) bool { return old.because == because }) {
			found = append(found, because)
		}
	}
	return strings.Join(found, ", ")
}

// note writes a record of the log itself, outside mu.
func (l *eventLog) note(d *eventDef, message string, f fields) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.record(l.make(d, where{}, message, f, 2))
}

// The goroutine that calls tick.

// startTicking starts the goroutine of an open log. The caller holds mu.
func (l *eventLog) startTicking() {
	if l.every <= 0 {
		return
	}
	t := &logTicker{stop: make(chan struct{}), done: make(chan struct{}), wake: make(chan struct{}, 1)}
	l.ticker = t
	go l.ticking(t, l.every)
}

// ticking calls tick at once, which removes old files at the start, then every
// interval and whenever it is woken.
func (l *eventLog) ticking(t *logTicker, every time.Duration) {
	defer close(t.done)
	clock := time.NewTicker(every)
	defer clock.Stop()
	for {
		l.tick(l.clock())
		select {
		case <-t.stop:
			return
		case <-clock.C:
		case <-t.wake:
		}
	}
}

func (l *eventLog) clock() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now()
}

// wake lets the goroutine tick now, for a removal. The caller holds mu.
func (l *eventLog) wake() {
	if l.ticker == nil {
		return
	}
	select {
	case l.ticker.wake <- struct{}{}:
	default:
	}
}

// stopTicking ends the goroutine and waits for it, outside mu.
func (l *eventLog) stopTicking() {
	l.mu.Lock()
	t := l.ticker
	l.ticker = nil
	l.mu.Unlock()
	if t != nil {
		close(t.stop)
		<-t.done
	}
}
