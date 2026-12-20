package main

import (
	"crypto/sha256"
	"os"
	"sort"
	"sync"
)

// The full texts that api/logs/raw made last. The details and the chat read a
// long row in parts of a few thousand characters, and a download reads all of
// it: each would otherwise read, decode and hide a line of up to 32 MB again.
// A text belongs to its file as it was: a file that was made again, or that
// changed behind the line where the text depends on it, makes the text again.

const (
	logRawKeptMost  = 4        // full texts kept
	logRawKeptBytes = 64 << 20 // of text, together
)

// logRawEntry is a full text, with the file and the secrets it was made from.
type logRawEntry struct {
	ref, view string
	secrets   string      // logReadSecretsKey before the text was made
	file      os.FileInfo // the file when the text was made
	stable    bool        // what the text depends on was all there, so a file that grew gives the same text
	text      string
}

// logRawKept are the texts, the newest last.
var logRawKept struct {
	sync.Mutex
	entries []logRawEntry
}

// logRawKeptText is the text kept for a ref and view of this file, hidden with
// these secrets, if any.
func logRawKeptText(ref, view, secrets string, f *logReadFile) (string, bool) {
	logRawKept.Lock()
	defer logRawKept.Unlock()
	for i := len(logRawKept.entries) - 1; i >= 0; i-- {
		entry := logRawKept.entries[i]
		same := entry.ref == ref && entry.view == view && entry.secrets == secrets && os.SameFile(entry.file, f.info)
		size := f.size() == entry.file.Size() || entry.stable && f.size() > entry.file.Size()
		if same && size && !f.info.ModTime().Before(entry.file.ModTime()) {
			return entry.text, true
		}
	}
	return "", false
}

// logRawKeep keeps a text in place of an older one of the same ref and view,
// and lets the oldest go when there are too many or they are too long.
func logRawKeep(entry logRawEntry) {
	if len(entry.text) > logRawKeptBytes {
		return
	}
	logRawKept.Lock()
	defer logRawKept.Unlock()
	kept := []logRawEntry{}
	size := len(entry.text)
	for i := len(logRawKept.entries) - 1; i >= 0; i-- {
		old := logRawKept.entries[i]
		if old.ref == entry.ref && old.view == entry.view || len(kept)+1 >= logRawKeptMost || size+len(old.text) > logRawKeptBytes {
			continue
		}
		kept = append([]logRawEntry{old}, kept...)
		size += len(old.text)
	}
	logRawKept.entries = append(kept, entry)
}

// logReadSecretsKey names the secrets that events.scrubber() hides now. A text
// or a row kept from an earlier request is used again only with the same
// secrets, as a value that became known since is hidden from then on
// (specification 6.7). The event log keeps no count of its changes, so this
// reads its secrets as its scrubber does.
func logReadSecretsKey() string {
	events.mu.Lock()
	values := append(events.secretValues(), events.env...)
	environ, reread := events.environ, events.reread
	events.mu.Unlock()
	if reread {
		values = append(values, environmentSecrets(environ())...)
	}
	sort.Strings(values)
	sum := sha256.New()
	for _, value := range values {
		sum.Write([]byte(value))
		sum.Write([]byte{0})
	}
	return string(sum.Sum(nil))
}
