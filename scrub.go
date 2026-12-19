package main

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Secrets are hidden before a text is written to the log or leaves the server
// for the Logs page, a download or the model (section 6.7 of the
// specification): the values of the settings and of the environment, and texts
// that look like a known kind of key. A whole line is scrubbed before it is cut.

const (
	hidden               = "[hidden]"
	minSettingSecret     = 4 // report.token and server.password
	minEnvironmentSecret = 8 // variables whose names look secret
)

// scrubber hides secrets in texts. It remembers an open private key from one
// line to the next, so each file or text gets a fresh one.
type scrubber struct {
	values *strings.Replacer // nil when there are no values
	inKey  bool              // a private key began on an earlier line
}

// secretForm is a text that looks like a known kind of key. One of probes must
// be in a text before the slower pattern is tried. replace may keep the words
// in front of the secret with ${1}.
type secretForm struct {
	probes  []string
	pattern *regexp.Regexp
	replace string
}

func form(pattern, replace string, probes ...string) secretForm {
	if replace == "" {
		replace = hidden
	}
	return secretForm{probes: probes, pattern: regexp.MustCompile(pattern), replace: replace}
}

var secretForms = []secretForm{
	// Anthropic, then OpenAI with sk-proj- and sk-svcacct-
	form(`\bsk-ant-[A-Za-z0-9_-]{16,}`, "", "sk-ant-"),
	form(`\bsk-[A-Za-z0-9_-]{20,}`, "", "sk-"),
	// GitHub and GitLab
	form(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`, "", "gh", "github_pat_"),
	form(`\bgl(?:pat|dt|rt|ptt|cbt|imt|soat|ft|oas|agent)-[A-Za-z0-9_-]{20,}`, "", "gl"),
	// AWS: an access key, and a secret key with its name
	form(`\b(?:AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16}\b`, "", "AKIA", "ASIA", "ABIA", "ACCA"),
	form(`(?i)(aws_?secret_?access_?key["']?\s*[:=]\s*["']?)[A-Za-z0-9/+=]{20,}`, "${1}"+hidden, "aws", "AWS", "Aws"),
	// Slack tokens and webhooks
	form(`\bx(?:ox[abposre]|app)-[A-Za-z0-9-]{10,}`, "", "xox", "xapp-"),
	form(`(hooks\.slack\.com/services/)[A-Za-z0-9_/-]+`, "${1}"+hidden, "hooks.slack.com"),
	// Authorization: Bearer …, and user:password@ in an address
	form(`(?i)(\bbearer\s+)[A-Za-z0-9._~+/=-]{8,}`, "${1}"+hidden, "earer", "EARER"),
	form(`([A-Za-z][A-Za-z0-9+.-]*://)[^\s/?#@:"'<>]+:[^\s/?#@"'<>]+@`, "${1}"+hidden+"@", "://"),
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
	head := ""
	if s.inKey {
		end := keyEnd.FindStringIndex(text)
		switch {
		case end != nil:
			head, text = hidden, text[end[1]:]
			s.inKey = false
		case isKeyBody(text):
			return hidden
		default:
			s.inKey = false
		}
	}
	if s.values != nil {
		text = s.values.Replace(text)
	}
	return head + hideForms(s.hideKeys(text))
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
// end is not in this line hides the rest of it, and the lines that follow.
func (s *scrubber) hideKeys(text string) string {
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
			s.inKey = true
			return b.String()
		}
		text = rest[end[1]:]
	}
}

// isKeyBody reports whether a line after the start of a private key belongs to
// it. A session line, which is JSON, never does.
func isKeyBody(line string) bool {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return false
	}
	return keyBody.MatchString(line)
}

// hideForms hides texts that look like a known kind of key.
func hideForms(text string) string {
	for _, f := range secretForms {
		if containsAny(text, f.probes) {
			text = f.pattern.ReplaceAllString(text, f.replace)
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

// settingSecrets are the secret values of the settings that are long enough.
func settingSecrets(s *settings) []string {
	var values []string
	for _, key := range [][2]string{{"report", "token"}, {"server", "password"}} {
		if secret := s.str(key[0], key[1]); len(secret) >= minSettingSecret {
			values = append(values, secret)
		}
	}
	return values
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

// claudeSecrets are the values in env of the service account's Claude settings,
// and of the managed settings, whose names look secret. A file that cannot be
// read has none.
func claudeSecrets() []string {
	paths := []string{managedSettings}
	if target, err := settingsTarget(""); err == nil {
		paths = append(paths, target)
	}
	var values []string
	for _, path := range paths {
		file, err := loadClaudeSettings(path)
		if err != nil {
			continue
		}
		variables, _ := file.tree["env"].(map[string]any)
		for name, value := range variables {
			if text, ok := value.(string); ok && secretKey.MatchString(name) && len(text) >= minEnvironmentSecret {
				values = append(values, text)
			}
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
