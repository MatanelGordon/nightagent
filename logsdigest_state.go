package main

import (
	"bytes"
	"sort"
	"unicode"
	"unicode/utf8"
)

// What a digest remembers of the lines it has read, kept between two requests
// so that the next one goes on behind the last line without reading it again
// (logsread_marks.go): the attempt, the model, the open tool calls, the calls
// whose result came last, what the harness said, and an open private key.

const (
	logDigestKeptCalls = 256       // open calls, and calls with a result, that a state keeps
	logDigestKeptText  = 256 << 10 // of what the harness said; a state with more is not kept
	logDigestKeptPlain = 64 << 10  // of the last line of plain text that a harness printed
)

// logDigestKept is a call by its id, at the line of its call or of its result.
type logDigestKept struct {
	id   string
	call logDigestCall
}

// logDigestState is a digest after a line.
type logDigestState struct {
	attempt int
	model   string
	calls   []logDigestKept // open calls, the oldest first
	results []logDigestKept // calls whose result came last, at the line of the result
	output  harnessOutput
	key     scrubber // the key state of the scrubber of the step log, for each stream, without its secrets
	window  bool
}

// openCalls are the calls without a result, at most logDigestKeptCalls of the
// latest. A part read from a window before a row starts with those before it.
func (d *logDigest) openCalls() []logDigestKept {
	var open []logDigestKept
	for id, call := range d.calls {
		if _, done := d.results[id]; !done {
			open = append(open, logDigestKept{id, call})
		}
	}
	return logDigestLatest(open)
}

// state is what the digest remembers, and false when what the harness said is
// too long to keep it.
func (d *logDigest) state() (logDigestState, bool) {
	var results []logDigestKept
	for id, at := range d.results {
		results = append(results, logDigestKept{id, logDigestCall{tool: d.calls[id].tool, input: d.calls[id].input, at: at}})
	}
	o := d.output
	o.plain = logDigestPlainTail(o.plain)
	size := len(o.plain) + len(o.lastText) + len(o.note) + len(o.failure) + len(o.session)
	if o.answer != nil {
		size += len(*o.answer)
	}
	key := *d.scrub
	key.values = nil // the next request hides with the secrets known then
	st := logDigestState{attempt: d.attempt, model: d.model, calls: d.openCalls(), results: logDigestLatest(results), output: o, key: key, window: d.window}
	return st, size <= logDigestKeptText
}

// logDigestPlainTail is a copy of what the digest needs of the plain text that
// a harness without JSON printed, which execute keeps up to 2 MB of for its
// answer: whether there is any (finish), and its last line (explanation). That
// is its last line that is not blank, at most logDigestKeptPlain bytes of it,
// with the newline that the next line goes on behind.
func logDigestPlainTail(plain []byte) []byte {
	end := len(bytes.TrimRightFunc(plain, unicode.IsSpace))
	if end == 0 {
		return nil
	}
	start := bytes.LastIndexByte(plain[:end], '\n') + 1
	start = max(start, end-logDigestKeptPlain)
	for start < end && !utf8.RuneStart(plain[start]) {
		start++
	}
	return append(append([]byte(nil), plain[start:end]...), '\n')
}

// logDigestLatest are at most logDigestKeptCalls of the calls, the latest by
// their line, the oldest first.
func logDigestLatest(calls []logDigestKept) []logDigestKept {
	sort.Slice(calls, func(i, j int) bool {
		return calls[i].call.at < calls[j].call.at || calls[i].call.at == calls[j].call.at && calls[i].id < calls[j].id
	})
	return calls[max(0, len(calls)-logDigestKeptCalls):]
}

// logDigestResume is a digest that goes on from a state, with the secrets of
// scrub and the key state of the state.
func logDigestResume(st logDigestState, scrub *scrubber) *logDigest {
	key := st.key
	key.values = scrub.values
	d := logDigestOpen(st.attempt, &key)
	d.model, d.output, d.window = st.model, st.output, st.window
	d.output.plain = append([]byte(nil), st.output.plain...)
	d.seed(st.calls, -1)
	for _, kept := range st.results {
		if _, known := d.calls[kept.id]; !known && kept.call.tool != "" {
			d.calls[kept.id] = kept.call
		}
		d.results[kept.id] = kept.call.at
	}
	return d
}

// seed lets the digest know the open calls whose line begins before before,
// or all of them when before is negative.
func (d *logDigest) seed(calls []logDigestKept, before int64) {
	for _, kept := range calls {
		if before < 0 || kept.call.at < before {
			d.calls[kept.id] = kept.call
		}
	}
}
