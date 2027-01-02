package main

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Secrets are hidden before a text is written to the log or leaves the server
// for the Activity page, a download or the model (section 6.7 of the
// specification): the values of the settings and of the environment, and texts
// that look like a known kind of key. A whole line is scrubbed before it is cut.

const (
	hidden               = "[hidden]"
	minSettingSecret     = 4 // report.token and server.password
	minEnvironmentSecret = 8 // variables whose names look secret
)

// scrubber hides secrets in texts. It remembers an open private key from one
// line to the next, so each file or text gets a fresh one. A step log mixes
// two streams, whose lines can arrive in any order: a key that began on a line
// with stderrMark is continued or ended only by such lines, and a key on the
// other lines only by those.
type scrubber struct {
	values    *strings.Replacer // nil when there are no values
	inKey     bool              // a private key began on an earlier line without stderrMark
	keyInJSON bool              // that line was JSON, so the next line of JSON is no part of it
	inErrKey  bool              // a private key began on an earlier line with stderrMark
}

// lineKind is the stream of a line, as far as its text shows it.
type lineKind int

const (
	plainLine lineKind = iota
	jsonLine           // a session line; the digest also cuts the mark off a line of standard error
	errorLine          // a line of the step log that begins with stderrMark
)

func kindOf(line string) lineKind {
	if strings.HasPrefix(line, stderrMark) {
		return errorLine
	}
	if trimmed := strings.TrimLeft(line, " \t"); strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return jsonLine
	}
	return plainLine
}

// keyOpen says whether a key that began earlier can go on in a line of this
// kind. A line of JSON never continues a key that a plain line began, because
// that may be a line of standard error whose mark the digest cut off. A marked
// line continues such a key too, because a raw line is read after the digest
// of the lines before it, which saw them without their marks.
func (s *scrubber) keyOpen(kind lineKind) bool {
	switch kind {
	case errorLine:
		return s.inErrKey || s.inKey && !s.keyInJSON
	case jsonLine:
		return s.inKey && s.keyInJSON
	}
	return s.inKey
}

// setKey opens or ends the key of the stream of a line.
func (s *scrubber) setKey(kind lineKind, open bool) {
	if kind == errorLine {
		s.inErrKey = open
		return
	}
	s.inKey, s.keyInJSON = open, open && kind == jsonLine
}

// secretForm is a text that looks like a known kind of key. One of probes must
// be in a text before the slower pattern is tried. replace may keep the words
// in front of the secret with ${1}. keep, when set, leaves a match that is an
// ordinary word after all.
type secretForm struct {
	probes  []string
	pattern *regexp.Regexp
	replace string
	keep    func(match string) bool
}

func form(pattern, replace string, probes ...string) secretForm {
	if replace == "" {
		replace = hidden
	}
	return secretForm{probes: probes, pattern: regexp.MustCompile(pattern), replace: replace}
}

// unless is a form that leaves the matches for which keep is true.
func (f secretForm) unless(keep func(match string) bool) secretForm {
	f.keep = keep
	return f
}

// minPlainBearer is the length from which a bearer value of letters alone is
// taken for a token: "authentication" is shorter.
const minPlainBearer = 16

// noDigit keeps a match without a digit: a slug such as sk-add-the-new-page,
// where an OpenAI key always has digits.
func noDigit(match string) bool { return !strings.ContainsAny(match, "0123456789") }

// plainBearer keeps a word after bearer that has letters alone and fewer than
// minPlainBearer characters, such as "Bearer authentication." A token has
// digits, dots, dashes, underscores or slashes, which no ordinary word has, so
// "Bearer my-secret-token" is hidden.
func plainBearer(match string) bool {
	words := strings.Fields(match)
	value := strings.TrimRight(words[len(words)-1], ".")
	return len(value) < minPlainBearer && strings.Trim(value, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz") == ""
}

var secretForms = []secretForm{
	// Anthropic, then OpenAI with sk-proj- and sk-svcacct-: 32 characters or
	// more with a digit, so that a branch such as translations-sk-SK-update is none
	form(`\bsk-ant-[A-Za-z0-9_-]{16,}`, "", "sk-ant-"),
	form(`\bsk-[A-Za-z0-9_-]{32,}`, "", "sk-").unless(noDigit),
	// GitHub and GitLab
	form(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`, "", "gh", "github_pat_"),
	form(`\bgl(?:pat|dt|rt|ptt|cbt|imt|soat|ft|oas|agent)-[A-Za-z0-9_-]{20,}`, "", "gl"),
	// NightAgent's own tokens for its MCP endpoint
	form(`\bnightagent_r[ow]_[A-Za-z0-9_-]{16,}`, "", "nightagent_r"),
	// AWS: an access key, and a secret key with its name
	form(`\b(?:AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16}\b`, "", "AKIA", "ASIA", "ABIA", "ACCA"),
	form(`(?i)(aws_?secret_?access_?key["']?\s*[:=]\s*["']?)[A-Za-z0-9/+=]{20,}`, "${1}"+hidden, "aws", "AWS", "Aws"),
	// Slack tokens and webhooks
	form(`\bx(?:ox[abposre]|app)-[A-Za-z0-9-]{10,}`, "", "xox", "xapp-"),
	form(`(hooks\.slack\.com/services/)[A-Za-z0-9_/-]+`, "${1}"+hidden, "hooks.slack.com"),
	// Authorization: Bearer …, and user information in an address
	form(`(?i)(\bbearer\s+)[A-Za-z0-9._~+/=-]{8,}`, "${1}"+hidden, "earer", "EARER").unless(plainBearer),
	form(`([A-Za-z][A-Za-z0-9+.-]*://)[^\s/?#@:"'<>]+(?::[^\s/?#@"'<>]+)?@`, "${1}"+hidden+"@", "://"),
}

var (
	keyBegin = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	keyEnd   = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----`)
	// keyBody is a line inside a private key: base64, a header such as
	// Proc-Type, or empty. isKeyBody leaves out lines of JSON.
	keyBody = regexp.MustCompile(`^[\sA-Za-z0-9+/=]*$|[A-Za-z0-9+/=]{16,}|^\s*[A-Za-z-]+: `)
)

// newScrubber hides the given values. The longest goes first, so a value that
// contains another is hidden whole.
func newScrubber(values []string) *scrubber {
	unique := map[string]bool{}
	for _, value := range values {
		if value != "" {
			unique[value] = true
		}
	}
	if len(unique) == 0 {
		return &scrubber{}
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

// fresh is a scrubber with the same secrets that knows of no open key, for a
// text of its own.
func (s *scrubber) fresh() *scrubber {
	return &scrubber{values: s.values}
}

// line hides the secrets of a whole line. Cut it only afterwards, or the start
// of a secret could stay.
func (s *scrubber) line(text string) string {
	head, kind := "", kindOf(text)
	if s.keyOpen(kind) {
		end := keyEnd.FindStringIndex(text)
		switch {
		case end != nil:
			head, text = hidden, text[end[1]:]
			s.setKey(kind, false)
		case isKeyBody(text):
			return hidden
		default:
			s.setKey(kind, false)
		}
	}
	if s.values != nil {
		text = s.values.Replace(text)
	}
	return head + hideForms(s.hideKeys(text, kind))
}

// text hides the secrets of a text of several lines, one after the other.
func (s *scrubber) text(text string) string {
	if !strings.Contains(text, "\n") {
		return s.line(text)
	}
	lines := strings.Split(text, "\n")
	scrubbed := make([]string, len(lines))
	for i, line := range lines {
		scrubbed[i] = s.line(line)
	}
	return strings.Join(scrubbed, "\n")
}

// hideKeys hides private keys from their first to their last line. A key whose
// end is not in this line hides the rest of it, and the lines of its stream
// that follow.
func (s *scrubber) hideKeys(text string, kind lineKind) string {
	if !strings.Contains(text, "PRIVATE KEY") {
		return text
	}
	var b strings.Builder
	for {
		begin := keyBegin.FindStringIndex(text)
		if begin == nil {
			b.WriteString(text)
			return b.String()
		}
		b.WriteString(text[:begin[0]])
		b.WriteString(hidden)
		rest := text[begin[1]:]
		end := keyEnd.FindStringIndex(rest)
		if end == nil {
			s.setKey(kind, true)
			return b.String()
		}
		text = rest[end[1]:]
	}
}

// isKeyBody reports whether a line after the start of a private key belongs to
// it. A session line, which is JSON, never does. A line that a harness wrote on
// standard error carries the step log's "[stderr] " in front, which is no JSON.
func isKeyBody(line string) bool {
	line = strings.TrimPrefix(line, stderrMark)
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return false
	}
	return keyBody.MatchString(line)
}

// hideForms hides texts that look like a known kind of key.
func hideForms(text string) string {
	for _, f := range secretForms {
		switch {
		case !containsAny(text, f.probes):
		case f.keep == nil:
			text = f.pattern.ReplaceAllString(text, f.replace)
		default:
			text = f.pattern.ReplaceAllStringFunc(text, func(match string) string {
				if f.keep(match) {
					return match
				}
				return f.pattern.ReplaceAllString(match, f.replace)
			})
		}
	}
	return text
}

func containsAny(text string, words []string) bool {
	for _, word := range words {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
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
