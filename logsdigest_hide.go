package main

import (
	"strings"
	"unicode"
)

// The texts of rows are hidden before they are cut (specification 6.7). A row
// shows at most a few hundred characters of a text that may hold megabytes, so
// only a window of it is hidden: its start or its end, logDigestSlack
// characters longer than the row shows, so that a secret across the window's
// edge lies behind what is shown. Hiding makes a text shorter, as [hidden] is
// shorter than most secrets, so a window that hiding shrank below that is
// hidden again twice as long, up to the whole text.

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
	return logDigestHideStart(func(window string) string { return s.fresh().text(window) }, text, limit)
}

// logDigestHideStart hides a start of text with hide. The window holds
// logDigestSlack shown characters more than limit; it is hidden again twice as
// long while the hidden window keeps no more than that, so that the part of a
// secret that the window's edge split stays behind the cut at limit.
func logDigestHideStart(hide func(string) string, text string, limit int) string {
	if strings.Contains(text, "PRIVATE KEY") {
		return hide(text)
	}
	keep := limit + logDigestSlack
	for n := keep; ; n *= 2 {
		window := logDigestShownHead(text, n)
		hidden := hide(window)
		if len(window) == len(text) || len(logDigestShownHead(hidden, keep)) < len(hidden) {
			return hidden
		}
	}
}

// logDigestHideTail is the end of a text: its secrets hidden, then cut to limit
// characters that begin with … when something was cut. The window is hidden
// again twice as long while hiding left no more than logDigestSlack characters
// in front of the end that is shown.
func logDigestHideTail(s *scrubber, text string, limit int) string {
	if strings.Contains(text, "PRIVATE KEY") {
		return logDigestTailCut(s.fresh().text(text), limit)
	}
	keep := limit + logDigestSlack
	for n := keep; ; n *= 2 {
		window := logDigestTail(text, n)
		hidden := s.fresh().text(window)
		if len(window) == len(text) || len(logDigestTail(hidden, keep)) < len(hidden) {
			return logDigestTailCut(hidden, limit)
		}
	}
}
