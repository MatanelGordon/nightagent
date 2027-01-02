package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// A record of the log: made, with secrets hidden and texts cut, and encoded
// as one line of JSON below 16 KB.

// make builds a record: its time, where it was written, and secrets hidden
// before texts are cut. depth counts the frames above make to the caller of
// the log. The caller holds mu.
func (l *eventLog) make(d *eventDef, at where, message string, f fields, depth int) record {
	r := record{
		Time: l.stamp(l.now()), Level: d.Level, Event: d.Name,
		Run: l.name(at.Run), Step: l.name(at.Step), Schedule: l.name(at.Schedule),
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

// name hides the secrets of a run, step or schedule, then cuts it. Short
// values of the settings stay (see minNameSecret).
func (l *eventLog) name(value string) string {
	if value == "" {
		return ""
	}
	return cutText(l.names.fresh().text(value), maxMessageChars)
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

// record sends a made record on: to seen and to the feed, then, if its level is
// wanted and it does not repeat an earlier one, to the journal and the file.
func (l *eventLog) record(r record) {
	if l.seen != nil {
		l.seen(r)
	}
	l.feed.take(r)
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
