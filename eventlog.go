package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The application log. Every record goes through emit with an event of the
// registry. This first version writes the system journal only; the files, their
// rotation and removal, folding and hidden secrets follow the specification,
// section 6.

// events is the log of this process. It writes files only after open, which the
// process that holds the lock of the results folder calls.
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
	Since    time.Time `json:"since"`           // since when
	Oldest   time.Time `json:"oldest"`          // the time of the oldest record
	Newest   time.Time `json:"newest"`          // and of the newest
}

type logState int

const (
	logNew logState = iota
	logOpen
	logClosed
)

// Lock order: recurring.files, then engine.mu, then eventLog.mu. The log never
// calls the engine.
type eventLog struct {
	mu      sync.Mutex
	journal io.Writer
	now     func() time.Time
	seen    func(record) // tests: every record, of every level, before folding
	level   string
	state   logState
	secrets map[string]bool // every secret of the settings since the start
}

func newEventLog(journal io.Writer) *eventLog {
	return &eventLog{journal: journal, now: time.Now, level: "info", secrets: map[string]bool{}}
}

// emit writes one record. It never fails and never waits for the engine.
func (l *eventLog) emit(d *eventDef, at where, message string, f fields) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.write(d, at, message, f, 3)
}

// open starts writing files. The caller holds the lock of the results folder.
func (l *eventLog) open(s *settings) lastRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.state = logOpen
	l.apply(s)
	return lastRecord{Stop: "none"}
}

// configure applies changed settings at once: the level counts from the next record.
func (l *eventLog) configure(s *settings) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.apply(s)
}

func (l *eventLog) apply(s *settings) {
	l.level = s.str("logs", "level")
	for _, key := range [][2]string{{"report", "token"}, {"server", "password"}} {
		if secret := s.str(key[0], key[1]); len(secret) >= minSettingSecret {
			l.secrets[secret] = true
		}
	}
}

// tick is called every 10 seconds: is the file still there, are folded records
// due, are files to be removed.
func (l *eventLog) tick(now time.Time) {}

// close writes what was folded, then this last record, and closes the file. A
// second call does nothing. Without open the record goes to the journal only.
func (l *eventLog) close(d *eventDef, message string, f fields) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.state == logClosed {
		return
	}
	l.write(d, where{}, message, f, 3)
	l.state = logClosed
}

// scrubber returns a new scrubber with the current and all earlier secrets.
func (l *eventLog) scrubber() *scrubber {
	l.mu.Lock()
	values := make([]string, 0, len(l.secrets))
	for secret := range l.secrets {
		values = append(values, secret)
	}
	l.mu.Unlock()
	return newScrubber(append(values, environmentSecrets()...))
}

func (l *eventLog) health() logHealth {
	return logHealth{Writable: true}
}

// write makes the record and sends it on. The caller holds l.mu; skip counts the
// frames above write, to find the line that wrote the record.
func (l *eventLog) write(d *eventDef, at where, message string, f fields, skip int) {
	r := record{Time: l.now(), Level: d.Level, Event: d.Name, Run: at.Run, Step: at.Step, Schedule: at.Schedule, Message: message, Data: fields{}, def: d}
	for key, value := range f {
		if err, ok := value.(error); ok {
			value = err.Error()
		}
		r.Data[key] = value
	}
	if _, file, line, ok := runtime.Caller(skip - 1); ok {
		r.Src = filepath.Base(file) + ":" + strconv.Itoa(line)
	}
	if l.seen != nil {
		l.seen(r)
	}
	if l.wanted(r) {
		fmt.Fprintln(l.journal, journalLine(r))
	}
}

// wanted reports whether the level lets a record through. A stop must always
// be readable, so service.* is written at every level.
func (l *eventLog) wanted(r record) bool {
	return strings.HasPrefix(r.Event, "service.") || slices.Index(logLevels, r.Level) <= slices.Index(logLevels, l.level)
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
	var keys []string
	for _, f := range r.def.Fields {
		if _, ok := r.Data[f.Name]; ok {
			keys = append(keys, f.Name)
		}
	}
	var others []string
	for key := range r.Data {
		if !slices.Contains(keys, key) {
			others = append(others, key)
		}
	}
	sort.Strings(others)
	for i, key := range append(keys, others...) {
		if i == 0 {
			words = append(words, "·")
		}
		words = append(words, key+"="+journalValue(r.Data[key]))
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
