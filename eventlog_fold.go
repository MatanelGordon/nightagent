package main

import (
	"regexp"
	"sort"
	"time"
)

// Folding: repeats of a folding event within ten minutes become one record.

// fold counts the repeats of a record of a folding event that was written at first.
type fold struct {
	first        time.Time
	repeats      int
	since, until time.Time
	latest       record
}

// folded counts a record of a folding event that repeats one written within
// ten minutes, instead of writing it.
func (l *eventLog) folded(r record) bool {
	key := r.def.foldKey(where{r.Run, r.Step, r.Schedule}, foldData(r))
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

// foldNoise is what changes in err from one repeat of the same situation to
// the next, for the events whose err holds such parts. Only the fold key
// leaves it out; the record keeps the whole text.
var foldNoise = map[*eventDef]*regexp.Regexp{serverProblem: serverNoise}

// foldData are the fields of a record as its fold key sees them.
func foldData(r record) fields {
	noise := foldNoise[r.def]
	text, ok := r.Data["err"].(string)
	if noise == nil || !ok {
		return r.Data
	}
	data := make(fields, len(r.Data))
	for key, value := range r.Data {
		data[key] = value
	}
	data["err"] = noise.ReplaceAllString(text, "$1")
	return data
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
