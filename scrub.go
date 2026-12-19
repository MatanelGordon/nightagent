package main

import (
	"os"
	"sort"
	"strings"
	"unicode/utf8"
)

// Secrets are hidden before a text is written to the log or leaves the server
// for the Logs page, a download or the model. This first version hides the
// values it is given; the patterns of known keys and private key blocks follow
// the specification, section 6.7.

const (
	hidden               = "[hidden]"
	minSettingSecret     = 4 // report.token and server.password
	minEnvironmentSecret = 8 // variables whose names look secret
)

// scrubber hides secret values in texts. It may remember an open private key
// from one line to the next, so each file or text gets a new one.
type scrubber struct {
	values *strings.Replacer
}

// newScrubber hides the given values. The longest goes first, so a value that
// contains another is hidden whole.
func newScrubber(values []string) *scrubber {
	unique := map[string]bool{}
	for _, value := range values {
		if value != "" {
			unique[value] = true
		}
	}
	sorted := make([]string, 0, len(unique))
	for value := range unique {
		sorted = append(sorted, value)
	}
	sort.Slice(sorted, func(i, j int) bool {
		return len(sorted[i]) > len(sorted[j]) || len(sorted[i]) == len(sorted[j]) && sorted[i] < sorted[j]
	})
	pairs := make([]string, 0, 2*len(sorted))
	for _, value := range sorted {
		pairs = append(pairs, value, hidden)
	}
	return &scrubber{values: strings.NewReplacer(pairs...)}
}

// line hides the secrets of a whole line. Cut it only afterwards, or the start
// of a secret could stay.
func (s *scrubber) line(text string) string {
	return s.values.Replace(text)
}

// environmentSecrets are the values of variables whose names look secret.
func environmentSecrets() []string {
	var values []string
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		if secretKey.MatchString(name) && len(value) >= minEnvironmentSecret {
			values = append(values, value)
		}
	}
	return values
}

// cutText shortens a text to at most limit characters. What is cut ends with ….
func cutText(text string, limit int) string {
	if limit < 1 {
		return ""
	}
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit-1]) + "…"
}
