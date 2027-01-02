package main

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestSFTPDetailCutsAtACharacter: a long error of a server is cut to the limit
// of a health check without half a character at its end.
func TestSFTPDetailCutsAtACharacter(t *testing.T) {
	for _, text := range []string{strings.Repeat("ä", 200), "x" + strings.Repeat("ä", 200), strings.Repeat("語", 134), strings.Repeat("a", 400)} {
		got := sftpDetail(errors.New(text))
		if len(got) > sftpDetailLimit {
			t.Errorf("%d bytes of %q…: the detail has %d bytes, over %d", len(text), text[:4], len(got), sftpDetailLimit)
		}
		if !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) {
			t.Errorf("%d bytes of %q…: the detail is cut inside a character: %q", len(text), text[:4], got[len(got)-8:])
		}
		if !strings.HasSuffix(got, "…") {
			t.Errorf("%d bytes of %q…: the detail does not say that it is cut", len(text), text[:4])
		}
	}
	short := strings.Repeat("ä", 150)
	if got := sftpDetail(errors.New(short)); got != short {
		t.Errorf("a text of %d bytes was changed: %d bytes", len(short), len(got))
	}
}
