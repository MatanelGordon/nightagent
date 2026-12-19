package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A log that cannot be written, the system journal, and the health of the
// log for the Logs page.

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
	l.journalOnly(r)
}

// notContinued says in the journal that the newest file could not be
// continued, because the half line a crash left at its end could not be cut
// off. The file keeps it and the next record starts a new file, so no record
// is missed and the log is not failed.
func (l *eventLog) notContinued(file string, err error) {
	l.journalOnly(l.make(logWriteFailed, where{}, "The newest log file cannot be continued, so a new one is started: "+err.Error(), fields{"file": file, "err": err}, 2))
}

// journalOnly writes a record of the log about itself to the journal, never to
// a file.
func (l *eventLog) journalOnly(r record) {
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

func (l *eventLog) toJournal(r record, data fields) {
	shown := r
	shown.Data = data
	fmt.Fprintln(l.journal, journalLine(shown))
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
