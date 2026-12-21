package main

import (
	"strings"
	"unicode"
)

// The texts of rows are hidden before they are cut (specification 6.7). A row
// shows at most a few hundred characters of a text that may hold megabytes, so
// the known secrets are hidden in all of it, but the forms of keys only in a
// window: its start or its end, logDigestSlack characters longer than the row
// shows, so that a key across the window's edge lies behind what is shown.
// Hiding makes a text shorter, as [hidden] is shorter than most secrets, so a
// window that hiding shrank below that is hidden again twice as long, up to
// the whole text.

// logDigestShownHead is the shortest start of a text that holds its first n
// characters as a row shows them: with each run of blanks and control
// characters folded into one space, and none at the start. Hiding that start
// before folding it hides a secret that blanks pull into the row's text, also
// one that a plain cut at n characters would split.
func logDigestShownHead(text string, n int) string {
	count, gap := 0, true
	for i, r := range text {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			if !gap {
				count++
			}
			gap = true
			continue
		}
		if count >= n {
			return text[:i]
		}
		gap = false
		count++
	}
	return text
}

// logDigestHideHead hides the secrets of the start of a text, as far as a cut to
// limit characters of the folded text needs. A text with a private key is
// hidden whole.
func logDigestHideHead(s *scrubber, text string, limit int) string {
	return logDigestHideStart(s, text, limit)
}

// logDigestHideStart hides a start of text. The known secrets are hidden in all
// of it first, as one may be longer than any window. The window holds
// logDigestSlack shown characters more than limit for the forms of keys; it is
// hidden again twice as long while the hidden window keeps no more than that,
// so that the part of a key that the window's edge split stays behind the cut
// at limit.
func logDigestHideStart(s *scrubber, text string, limit int) string {
	if strings.Contains(text, "PRIVATE KEY") {
		return s.fresh().text(text)
	}
	keep := limit + logDigestSlack
	text = logDigestValues(s, text, keep)
	for n := keep; ; n *= 2 {
		window := logDigestShownHead(text, n)
		hidden := s.fresh().text(window)
		if len(window) == len(text) || len(logDigestShownHead(hidden, keep)) < len(hidden) {
			return hidden
		}
	}
}

// logDigestHideTail is the end of a text: its secrets hidden, then cut to limit
// characters that begin with … when something was cut. The known secrets are
// hidden in all of it first; the window is hidden again twice as long while
// hiding left no more than logDigestSlack characters in front of the end that
// is shown.
func logDigestHideTail(s *scrubber, text string, limit int) string {
	if strings.Contains(text, "PRIVATE KEY") {
		return logDigestTailCut(s.fresh().text(text), limit)
	}
	keep := limit + logDigestSlack
	text = logDigestValues(s, text, keep)
	for n := keep; ; n *= 2 {
		window := logDigestWholeWords(text, logDigestTail(text, n))
		hidden := s.fresh().text(window)
		if len(window) == len(text) || len(logDigestTail(hidden, keep)) < len(hidden) {
			return logDigestTailCut(hidden, limit)
		}
	}
}

// logDigestWholeWords moves the start of a window at the end of a text back to
// the beginning of the word it splits, and over the word before it, so that the
// forms of keys see a key whole: "Bearer" and a value longer than the window.
func logDigestWholeWords(text, window string) string {
	start := len(text) - len(window)
	if start == 0 || logDigestBlank(text[start-1]) || logDigestBlank(text[start]) {
		return window
	}
	for start > 0 && !logDigestBlank(text[start-1]) {
		start--
	}
	for start > 0 && (text[start-1] == ' ' || text[start-1] == '\t') {
		start--
	}
	for start > 0 && !logDigestBlank(text[start-1]) {
		start--
	}
	return text[start:]
}

func logDigestBlank(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

// logDigestValues hides the known secrets in a text that a window of keep
// characters may cut. A known secret has no bound on its length, so a window
// that splits one could show its start; replacing them all is quick, unlike
// the patterns of the forms of keys, which are tried in the window only.
func logDigestValues(s *scrubber, text string, keep int) string {
	if s.values == nil || len(text) <= keep {
		return text // the window holds all of it
	}
	return s.values.Replace(text)
}
