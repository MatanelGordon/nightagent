package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Known keys are made from parts here, so that no scanner takes this file for
// one that holds real keys.
func fakeKey(prefix string, n int) string {
	return prefix + strings.Repeat("A1b2C3d4E5", n/10+1)[:n]
}

// TestScrub: every kind of secret of section 6.7 is hidden, before a text is cut,
// and the text around it stays.
func TestScrub(t *testing.T) {
	at := time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC)

	t.Run("settings from 4 characters", func(t *testing.T) {
		l := openTestLog(t, at, func(c config) {
			c["report"]["token"] = "zq4w"
			c["server"]["username"] = "night"
			c["server"]["password"] = "pq3"
		})
		if got := l.scrubber().line("token zq4w, password pq3."); got != "token [hidden], password pq3." {
			t.Errorf("scrubbed: %q", got)
		}
		l.emit(stepWaiting, where{Run: "r"}, "Waits for zq4w", fields{"waits": 1, "retry_at": at, "err": "the limit zq4w"})
		line := l.lines(t)[0]
		if strings.Contains(line, "zq4w") || !strings.Contains(line, `"message":"Waits for [hidden]"`) || !strings.Contains(line, `"err":"the limit [hidden]"`) {
			t.Errorf("a record shows the token: %s", line)
		}
		if journal := l.journal.String(); strings.Contains(journal, "zq4w") || !strings.Contains(journal, "[hidden]") {
			t.Errorf("the journal shows the token: %s", journal)
		}
		short := openTestLog(t, at, func(c config) { c["report"]["token"] = "zq3" })
		if got := short.scrubber().line("token zq3"); got != "token zq3" {
			t.Errorf("a token of 3 characters: %q", got)
		}
	})

	t.Run("environment and Claude settings from 8 characters", func(t *testing.T) {
		claude := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", claude)
		must(t, os.WriteFile(filepath.Join(claude, "settings.json"), []byte(`{"env":{"GATEWAY_AUTH_TOKEN":"clsec888","OTHER_SECRET":"clsec77","PLAIN_NAME":"clplain88"}}`), 0600))
		t.Setenv("NIGHTLY_API_TOKEN", "envsec88")
		t.Setenv("NIGHTLY_SHORT_TOKEN", "envsec7")
		t.Setenv("NIGHTLY_PLAIN", "envplain8")
		l := openTestLog(t, at, nil)
		text := "envsec88 envsec7 envplain8 clsec888 clsec77 clplain88"
		want := "[hidden] envsec7 envplain8 [hidden] clsec77 clplain88"
		if got := l.scrubber().line(text); got != want {
			t.Errorf("scrubbed: %q", got)
		}
		l.emit(stepWaiting, where{}, "Waits", fields{"waits": 1, "retry_at": at, "err": text})
		if line := l.lines(t)[0]; !strings.Contains(line, `"err":"`+want+`"`) {
			t.Errorf("record: %s", line)
		}
	})

	t.Run("known forms", func(t *testing.T) {
		s := newScrubber(nil)
		for _, c := range []struct{ name, text, want string }{
			{"Anthropic", "key " + fakeKey("sk-ant-api03-", 60) + " end", "key [hidden] end"},
			{"OpenAI project", `"` + fakeKey("sk-proj-", 48) + `"`, `"[hidden]"`},
			{"OpenAI", "OPENAI_API_KEY=" + fakeKey("sk-", 48), "OPENAI_API_KEY=[hidden]"},
			{"GitHub", "token " + fakeKey("gh"+"p_", 36) + ".", "token [hidden]."},
			{"GitHub fine-grained", fakeKey("github"+"_pat_", 82), "[hidden]"},
			{"GitLab", "x " + fakeKey("gl"+"pat-", 20) + " y", "x [hidden] y"},
			{"AWS key", "id=" + "AK" + "IA" + "QWERTYUIOP123456" + ";", "id=[hidden];"},
			{"AWS secret", "aws_secret_access_key = " + fakeKey("wJalr/", 34), "aws_secret_access_key = [hidden]"},
			{"Slack", "slack " + fakeKey("xo"+"xb-1234567890-", 30) + " ok", "slack [hidden] ok"},
			{"Slack hook", "post to https://hooks.slack.com/services/T0000/B0000/" + fakeKey("", 24) + " now", "post to https://hooks.slack.com/services/[hidden] now"},
			{"Bearer", "Authorization: Bearer " + fakeKey("eyJ", 30) + " sent", "Authorization: Bearer [hidden] sent"},
			{"Bearer with dots", "bearer abc.def.ghi", "bearer [hidden]"},
			{"Bearer of letters", "Bearer abcdefghijklmnop", "Bearer [hidden]"},
			// Short, but with a sign that no ordinary word has (review 2, nemotron-3)
			{"Bearer with dashes", "Authorization: Bearer my-secret-token", "Authorization: Bearer [hidden]"},
			{"Bearer with underscores", "bearer my_secret_tok", "bearer [hidden]"},
			{"Bearer with a slash", "Bearer abc/defgh", "Bearer [hidden]"},
			{"user:password@", "clone https://night:hunter2@git.example.com/repo.git failed", "clone https://[hidden]@git.example.com/repo.git failed"},
			{"user@", "Post https://url-user-value-3915@git.example.com/repo.git failed", "Post https://[hidden]@git.example.com/repo.git failed"},
		} {
			if got := s.line(c.text); got != c.want {
				t.Errorf("%s: %q, want %q", c.name, got, c.want)
			}
		}
		for _, plain := range []string{
			"task-runner finished", "a bearer of good news", "https://git.example.com/repo.git", "risk-assessment-and-planning-for-the-night", "mail night@example.com",
			// Ordinary words in the place of a key
			"branch nightagent/translations-sk-SK-update-missing-keys", "feature/sk-add-the-new-payment-provider-integration-now",
			"The server wants Bearer authentication", "The server wants Bearer authentication.", "Send a Bearer credential, not Basic",
		} {
			if got := s.line(plain); got != plain {
				t.Errorf("%q became %q", plain, got)
			}
		}
	})

	// A short value of the settings, such as a password 1700, is no part of a
	// name of a run, step or schedule, which NightAgent makes or checks itself.
	// A longer value and a known form of key still are.
	t.Run("names of runs, steps and schedules", func(t *testing.T) {
		long := "night-password-1234"
		l := openTestLog(t, at, func(c config) {
			c["server"]["username"] = "night"
			c["server"]["password"] = "1700"
			c["report"]["token"] = long
		})
		key := fakeKey("gh"+"p_", 36)
		l.emit(runPaused, where{Run: "2026-12-18_1700", Step: "1700-review.md", Schedule: "daily 1700"}, "Run 2026-12-18_1700 paused", nil)
		l.emit(runPaused, where{Run: "2026-12-18_1700", Step: "02a-" + long + ".md", Schedule: "deploy " + key}, "Paused", nil)
		records := l.records(t)
		first, second := records[0], records[1]
		if first["run"] != "2026-12-18_1700" || first["step"] != "1700-review.md" || first["schedule"] != "daily 1700" || first["message"] != "Run 2026-12-18_[hidden] paused" {
			t.Errorf("a short value: %v", first)
		}
		if second["step"] != "02a-[hidden].md" || second["schedule"] != "deploy [hidden]" {
			t.Errorf("a long value and a key: %v", second)
		}
		if journal := l.journal.String(); !strings.Contains(journal, "run=2026-12-18_1700 step=1700-review.md") || strings.Contains(journal, long) || strings.Contains(journal, key) {
			t.Errorf("journal:\n%s", journal)
		}
	})

	t.Run("private keys", func(t *testing.T) {
		begin, end := "-----BEGIN RSA PRIVATE KEY-----", "-----END RSA PRIVATE KEY-----"
		body := fakeKey("MIIEowIBAAKCAQEA", 64)
		inJSON := `{"type":"tool_result","content":"` + begin + `\n` + body + `\n` + body + `\n` + end + `\n","more":"kept"}`
		if got := newScrubber(nil).line(inJSON); got != `{"type":"tool_result","content":"[hidden]\n","more":"kept"}` {
			t.Errorf("in one JSON string: %s", got)
		}
		s := newScrubber(nil)
		lines := []string{"before", "-----BEGIN OPENSSH PRIVATE KEY-----", body, body, "Ab3=", "-----END OPENSSH PRIVATE KEY----- after", "after"}
		want := []string{"before", "[hidden]", "[hidden]", "[hidden]", "[hidden]", "[hidden] after", "after"}
		for i, line := range lines {
			if got := s.line(line); got != want[i] {
				t.Errorf("line %d: %q, want %q", i, got, want[i])
			}
		}
		if got := newScrubber(nil).text(strings.Join(lines, "\n")); got != strings.Join(want, "\n") {
			t.Errorf("as one text: %q", got)
		}
		// A harness that prints a key on standard error: every line of the step
		// log carries "[stderr] ", which must not pass for a JSON line.
		onError := newScrubber(nil)
		for i, line := range lines {
			if got := onError.line(stderrMark + line); strings.Contains(got, body) || strings.Contains(got, "Ab3=") {
				t.Errorf("line %d on standard error: %q", i, got)
			}
		}
		// A key that is cut before its end hides the rest of its line, but the
		// next session line is not part of it.
		cut := newScrubber(nil)
		if got := cut.line(`{"content":"` + begin + `\n` + body + `"}`); got != `{"content":"[hidden]` {
			t.Errorf("a cut key: %q", got)
		}
		if got := cut.line(`{"type":"assistant","id":"msg_01ABCDEFGHIJKLMNOPQRSTUV"}`); got != `{"type":"assistant","id":"msg_01ABCDEFGHIJKLMNOPQRSTUV"}` {
			t.Errorf("the line after a cut key: %q", got)
		}
	})

	t.Run("hidden before the cut", func(t *testing.T) {
		l := openTestLog(t, at, func(c config) { c["report"]["token"] = "zq4wSECRET" })
		err := strings.Repeat("x", maxTextChars-5) + "zq4wSECRET" + strings.Repeat("y", 100)
		l.emit(stepWaiting, where{}, strings.Repeat("m", maxMessageChars-3)+"zq4wSECRET", fields{"waits": 1, "retry_at": at, "err": err})
		r := l.records(t)[0]
		got := r["data"].(map[string]any)["err"].(string)
		if strings.Contains(got, "zq4") || !strings.HasSuffix(got, "…") || utf8.RuneCountInString(got) != maxTextChars {
			t.Errorf("err ends in %q", got[len(got)-30:])
		}
		if message := r["message"].(string); strings.Contains(message, "zq4") || utf8.RuneCountInString(message) != maxMessageChars {
			t.Errorf("message ends in %q", message[len(message)-30:])
		}
		lines := lastLines(strings.Repeat("z", 296)+"zq4wSECRET\nnext", l.scrubber())
		if strings.Contains(strings.Join(lines, "\n"), "zq4") {
			t.Errorf("last lines: %q", lines)
		}
	})

	t.Run("one secret inside another", func(t *testing.T) {
		s := newScrubber([]string{"inner", "outer-inner-outer", "abcd1234"})
		if got := s.line("a outer-inner-outer b inner c"); got != "a [hidden] b [hidden] c" {
			t.Errorf("scrubbed: %q", got)
		}
		if got := s.line("https://night:abcd1234@git.example.com"); got != "https://[hidden]@git.example.com" {
			t.Errorf("a value inside an address: %q", got)
		}
	})

	t.Run("a changed value", func(t *testing.T) {
		l := openTestLog(t, at, func(c config) { c["report"]["token"] = "old-zq4w" })
		l.s.values["report"]["token"] = "new-zq4w"
		l.configure(l.s)
		if got := l.scrubber().line("old-zq4w new-zq4w"); got != "[hidden] [hidden]" {
			t.Errorf("scrubbed: %q", got)
		}
		l.emit(stepWaiting, where{}, "Waits", fields{"waits": 1, "retry_at": at, "err": "old-zq4w new-zq4w"})
		if line := l.lines(t)[0]; !strings.Contains(line, `"err":"[hidden] [hidden]"`) {
			t.Errorf("record: %s", line)
		}
	})

	t.Run("password as a word", func(t *testing.T) {
		l := openTestLog(t, at, func(c config) {
			c["server"]["username"] = "night"
			c["server"]["password"] = "s3cr3t-pass"
		})
		text := `the "password" field is empty; password: required`
		if got := l.scrubber().line(text); got != text {
			t.Errorf("scrubbed: %q", got)
		}
	})
}

// A scrubber is fast enough to run on every record.
func BenchmarkScrub(b *testing.B) {
	s := newScrubber([]string{"zq4wSECRET", "another-secret-value"})
	text := "02a-refactor failed after 4 attempts: the harness reported: tests failed in /home/night/repo/src/main.go:42"
	for i := 0; i < b.N; i++ {
		s.fresh().text(text)
	}
}
