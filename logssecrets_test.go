package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// TestLogSecrets (A7; tests.md, section 4, page-join): one secret each in the
// settings, the environment, Claude's settings and an agent's session reaches
// none of the ways out of the log: the files NightAgent writes, the range, a
// raw line, the three downloads, the ZIP, and what the model server got from
// the chat. The step log on disk, the answers and what reports send to the
// model stay as they were before the log (specification 6.7), so they are not
// asked here; the step log is read only to prove that the secrets were there.

const (
	logSecretSetting = "tok-setting-5150"       // report.token, hidden from 4 characters on
	logSecretEnv     = `env"secret-8812`        // a variable whose name looks secret, from 8; JSON writes its quote as \"
	logSecretClaude  = "claude-env-secret-3141" // env of the service account's Claude settings, from 8
	// The agent prints a GitHub token, known by its form only, and a private key over three lines.
	logSecretSession = "ghp_LogSecretsTest0123456789abcdefABCDEF"
	logSecretKeyBody = "b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW"
	logSecretsDone   = "1a-done.md"
	logSecretsFailed = "1b-failed.md"
)

var logSecrets = []string{logSecretSetting, logSecretEnv, logSecretClaude, logSecretSession, logSecretKeyBody}

// logSecretsHarness prints every secret the way an agent would. The done step
// writes Claude's stream-json: a text, a command and its failed result, and
// the answer. The failed step writes only to standard error, so that its lines
// keep their order in the step log: the secrets, a private key over three
// lines, and the secrets again in its last line, which the record of the
// failed step keeps.
const logSecretsHarness = `#!/bin/sh
case "$1" in
*FAIL-ALWAYS*)
	{
		echo 'The settings hold @RAW_SETTING@, the environment @RAW_ENV@, the Claude settings @RAW_CLAUDE@, and git uses @RAW_SESSION@.'
		echo "-----BEGIN OPENSSH PRIVATE KEY-----"
		echo "@KEYBODY@"
		echo "-----END OPENSSH PRIVATE KEY-----"
		echo 'the model server refused @RAW_SETTING@ @RAW_ENV@ @RAW_CLAUDE@ @RAW_SESSION@'
	} >&2
	exit 1 ;;
esac
cat <<'EOF'
{"type":"system","subtype":"init","session_id":"secrets-1"}
{"type":"assistant","message":{"content":[{"type":"text","text":"The settings hold @SETTING@, the environment @ENV@, Claude's settings @CLAUDE@, and git uses @SESSION@."}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_s1","name":"Bash","input":{"command":"curl -H 'X-Key: @SETTING@' -u @ENV@ https://model.invalid"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_s1","content":"refused @CLAUDE@ @SESSION@","is_error":true}]}}
{"type":"result","subtype":"success","result":"Done. It used @SETTING@, @ENV@, @CLAUDE@ and @SESSION@."}
EOF
`

// inJSON is a text as it stands inside a JSON string.
func inJSON(text string) string {
	b, _ := json.Marshal(text)
	return string(b[1 : len(b)-1])
}

// logSecretsSettings: the harness above, the stand-in model for reports and
// the chat, and the token in the settings.
func logSecretsSettings(t *testing.T, model string) *settings {
	t.Helper()
	dir := t.TempDir()
	harness := filepath.Join(dir, "harness")
	shell := func(text string) string { return strings.ReplaceAll(text, "'", `'\''`) }
	write(t, harness, strings.NewReplacer(
		"@SETTING@", inJSON(logSecretSetting), "@ENV@", inJSON(logSecretEnv), "@CLAUDE@", inJSON(logSecretClaude), "@SESSION@", inJSON(logSecretSession),
		"@RAW_SETTING@", shell(logSecretSetting), "@RAW_ENV@", shell(logSecretEnv), "@RAW_CLAUDE@", shell(logSecretClaude), "@RAW_SESSION@", shell(logSecretSession),
		"@KEYBODY@", logSecretKeyBody).Replace(logSecretsHarness))
	must(t, os.Chmod(harness, 0700))
	cwd, err := os.Getwd()
	must(t, err)
	return testSettings(t, func(c config) {
		c["harness"]["command"] = []string{harness, "{prompt}"}
		c["report"]["url"] = model
		c["report"]["token"] = logSecretSetting
		c["report"]["context_window"] = 64000
		c["report"]["reserved_output"] = 4096
		c["logs"]["chat_template"] = filepath.Join(cwd, "templates", "logs-chat.txt")
	})
}

// logSecretsPlant puts the secret of the environment and of Claude's settings
// where NightAgent looks for them when its log opens.
func logSecretsPlant(t *testing.T) {
	t.Helper()
	t.Setenv("NIGHTAGENT_LOG_SECRETS_TOKEN", logSecretEnv)
	claude := t.TempDir()
	b, err := json.Marshal(map[string]any{"env": map[string]string{"ANTHROPIC_AUTH_TOKEN": logSecretClaude, "ANTHROPIC_MODEL": "a-model"}})
	must(t, err)
	write(t, filepath.Join(claude, "settings.json"), string(b))
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
}

// logSecretsGet answers a GET of the Activity page and fails unless it is 200.
func logSecretsGet(t *testing.T, e *engine, target string) string {
	t.Helper()
	response := send(e, "GET", target, "", nil)
	if response.Code != 200 {
		t.Fatalf("GET %s: %d %s", target, response.Code, response.Body)
	}
	return response.Body.String()
}

// logSecretsZip are the files of a ZIP, by name.
func logSecretsZip(t *testing.T, body string) map[string]string {
	t.Helper()
	archive, err := zip.NewReader(strings.NewReader(body), int64(len(body)))
	must(t, err)
	files := map[string]string{}
	for _, file := range archive.File {
		f, err := file.Open()
		must(t, err)
		b, err := io.ReadAll(f)
		f.Close()
		must(t, err)
		files[file.Name] = string(b)
	}
	return files
}

// logSecretsRows are the rows of a range, and its session rows by ref.
func logSecretsRows(t *testing.T, body string) (rows []map[string]any, sessions []string) {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		var row map[string]any
		must(t, json.Unmarshal([]byte(line), &row))
		ref, _ := row["ref"].(string)
		if ref == "" {
			continue
		}
		rows = append(rows, row)
		if strings.HasPrefix(ref, "s:") {
			sessions = append(sessions, ref)
		}
	}
	return rows, sessions
}

// logSecretsChat makes the three kinds of chat call about the night, with the
// rows of the range as results and the secrets typed into the question, and
// gives back what the model server got.
func logSecretsChat(t *testing.T, e *engine, model, id string, rows []map[string]any) map[string]string {
	t.Helper()
	// A private key is known by its first line, so only the others can be typed alone.
	typed := strings.Join([]string{logSecretSetting, logSecretEnv, logSecretClaude, logSecretSession}, " ")
	var results strings.Builder
	results.WriteString("RESULT sql: rows 1-" + fmt.Sprint(len(rows)) + " of " + fmt.Sprint(len(rows)) + "\nid | event | message\n")
	failedRow := 0
	for i, row := range rows {
		fmt.Fprintf(&results, "%d | %v | %v\n", i+1, row["event"], row["message"])
		if row["event"] == "step.failed" {
			failedRow = i + 1
		}
	}
	overview := fmt.Sprintf("RANGE the night of the test\nCOMPLETE yes\nRUNS %s: 2 steps, 1 done, 1 failed\nFAILED [#%d] %s after 1 attempt", id, failedRow, logSecretsFailed)
	chatTestForget(t, model) // the reports of the night
	for _, kind := range logsChatKinds {
		ask := map[string]any{"kind": kind, "overview": overview, "history": "EARLIER\nQ: " + typed, "question": "Why did 1b-failed fail? " + typed,
			"work": "- load " + id + "/" + logSecretsFailed + ": " + fmt.Sprint(len(rows)) + " rows", "results": results.String(), "lookups_left": 7,
			"part": 0, "parts": 0, "look_for": "", "spent": map[string]any{"calls": 0, "prompt": 0, "completion": 0, "ms": 0}}
		if kind == "notes" {
			ask["part"], ask["parts"], ask["look_for"] = 1, 1, typed
		}
		if response := chatTestPost(t, e, ask); response.Code != 200 {
			t.Fatalf("the chat call %s: %d %s", kind, response.Code, response.Body)
		}
	}
	got := map[string]string{}
	for i, call := range chatTestCalls(t, model) {
		got[fmt.Sprintf("what the model server got, call %d (%s)", i+1, call.Kind)] = string(call.Body)
	}
	if len(got) != len(logsChatKinds) {
		t.Fatalf("the model server got %d calls, want %d", len(got), len(logsChatKinds))
	}
	return got
}

func TestLogSecrets(t *testing.T) {
	logSecretsPlant(t)
	model := startStandinModel(t)
	s := logSecretsSettings(t, model)
	prompts(t, s, map[string]string{
		logSecretsDone:   "Do the work",
		logSecretsFailed: "---\nmax_retries: 0\n---\nFAIL-ALWAYS Do the work",
	})
	journal := captureJournal(t)
	e, err := newEngine(s)
	must(t, err)
	t.Cleanup(e.close)
	e.mode = "serve"
	e.started("127.0.0.1:0", "NightAgent "+version+" listening on 127.0.0.1:0")
	e.startLoop()
	id := startTest(t, e)
	night := finish(t, e, id, func(r *run) bool {
		return ended(r) && r.getStep(logSecretsDone).Report == "ready" && r.getStep(logSecretsFailed).Report == "ready"
	})
	if done, failed := night.getStep(logSecretsDone).Status, night.getStep(logSecretsFailed).Status; done != "done" || failed != "failed" {
		t.Fatalf("the steps ended %s and %s, want done and failed", done, failed)
	}
	// The sources hold every secret, or the rest proves nothing.
	for _, step := range []string{logSecretsDone, logSecretsFailed} {
		b, err := os.ReadFile(logReadStepLog(s.folder("results"), where{Run: id, Step: step}))
		must(t, err)
		for _, secret := range logSecrets {
			if step == logSecretsDone && secret == logSecretKeyBody {
				continue
			}
			if !strings.Contains(string(b), secret) && !strings.Contains(string(b), inJSON(secret)) {
				t.Fatalf("the session of %s lacks %q, so the test proves nothing", step, secret)
			}
		}
	}

	out := map[string]string{}
	whole := "from=" + url.QueryEscape(night.Started.Add(-time.Minute).UTC().Format(time.RFC3339)) + "&app=1&steps=all"
	out["the range"] = logSecretsGet(t, e, "/api/logs/range?"+whole)
	rows, sessions := logSecretsRows(t, out["the range"])
	if len(sessions) == 0 {
		t.Fatal("the range has no session rows")
	}
	for _, ref := range sessions {
		for _, view := range []string{"line", "text"} {
			out["the raw "+view+" of "+ref] = logSecretsGet(t, e, "/api/logs/raw?ref="+url.QueryEscape(ref)+"&view="+view+"&offset=0&length=262144")
		}
		out["the raw line of "+ref+" as a download"] = logSecretsGet(t, e, "/api/logs/raw?ref="+url.QueryEscape(ref)+"&view=line&download=1")
	}
	out["the range as JSON lines"] = logSecretsGet(t, e, "/api/logs/download?format=jsonl&"+whole)
	out["the range as text"] = logSecretsGet(t, e, "/api/logs/download?format=text&"+whole)
	files := logSecretsZip(t, logSecretsGet(t, e, "/api/logs/download?run="+url.QueryEscape(id)))
	for name, text := range files {
		out["the ZIP's "+name] = text
	}
	for name, text := range logSecretsChat(t, e, model, id, rows) {
		out[name] = text
	}
	e.shutdown("signal", nil)
	logFiles, err := filepath.Glob(filepath.Join(s.folder("logs"), "*"))
	must(t, err)
	if len(logFiles) == 0 {
		t.Fatal("NightAgent wrote no log file")
	}
	for _, file := range logFiles {
		b, err := os.ReadFile(file)
		must(t, err)
		out["the log file "+filepath.Base(file)] = string(b)
	}
	out["the journal"] = journal.String()

	names := make([]string, 0, len(out))
	for name := range out {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		for _, secret := range logSecrets {
			if strings.Contains(out[name], secret) || strings.Contains(out[name], inJSON(secret)) {
				t.Errorf("%s holds the secret %q", name, secret)
			}
		}
	}
	// Each way out had a secret to hide, so a test that never met one cannot pass.
	for _, name := range []string{"the range", "the range as JSON lines", "the range as text", "the ZIP's " + id + "/records.jsonl",
		"the ZIP's " + id + "/sessions/" + logSecretsFailed + ".log", "the ZIP's " + id + "/answers/" + logSecretsDone, "the journal"} {
		if !strings.Contains(out[name], hidden) {
			t.Errorf("%s hides nothing: %.400s", name, out[name])
		}
	}
	hiddenIn := func(prefix string) bool {
		for name, text := range out {
			if strings.HasPrefix(name, prefix) && strings.Contains(text, hidden) {
				return true
			}
		}
		return false
	}
	for _, prefix := range []string{"the raw line of ", "the raw text of ", "the log file ", "what the model server got"} {
		if !hiddenIn(prefix) {
			t.Errorf("no %s… hides anything", prefix)
		}
	}
}
