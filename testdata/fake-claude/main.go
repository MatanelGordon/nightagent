package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func main() {
	body, session := "", ""
	for i, arg := range os.Args {
		if i+1 == len(os.Args) {
			break
		}
		if arg == "-p" {
			body = os.Args[i+1]
		}
		if arg == "--resume" {
			session = os.Args[i+1]
		}
	}
	state := os.Getenv("FAKE_CLAUDE_STATE")
	if state == "" {
		state = os.TempDir()
	}
	if session == "" {
		f, err := os.CreateTemp(state, "nightagent-fake-*")
		if err != nil {
			panic(err)
		}
		session = filepath.Base(f.Name())
		if _, err = f.WriteString(body); err != nil {
			panic(err)
		}
		if err = f.Close(); err != nil {
			panic(err)
		}
	} else {
		saved, err := os.ReadFile(filepath.Join(state, filepath.Base(session)))
		if err != nil {
			write(map[string]any{"type": "result", "subtype": "error", "is_error": true, "result": "Session not found"})
			os.Exit(1)
		}
		body = string(saved)
	}
	write(map[string]any{"type": "system", "subtype": "init", "session_id": session})
	write(map[string]any{"type": "assistant", "session_id": session, "message": map[string]any{"content": []map[string]string{{"type": "text", "text": "Fake Claude started " + session}}}})
	writeTools(session, body)
	if pause := regexp.MustCompile(`\[SLEEP:([^\]]+)\]`).FindStringSubmatch(body); pause != nil {
		d, _ := time.ParseDuration(pause[1])
		time.Sleep(d)
	}
	if strings.Contains(body, "[HANG]") {
		for {
			time.Sleep(time.Minute)
		}
	}
	if budget := regexp.MustCompile(`\[BUDGET:(\d+)\]`).FindStringSubmatch(body); budget != nil {
		target, _ := strconv.Atoi(budget[1])
		counter := filepath.Join(state, session+".count")
		raw, _ := os.ReadFile(counter)
		n, _ := strconv.Atoi(string(raw))
		if n < target {
			if err := os.WriteFile(counter, []byte(strconv.Itoa(n+1)), 0600); err != nil {
				panic(err)
			}
			fmt.Fprintln(os.Stderr, "Usage limit reached")
			write(map[string]any{"type": "result", "subtype": "error", "is_error": true, "session_id": session, "result": "Rate limit reached"})
			os.Exit(1)
		}
	}
	if strings.Contains(body, "[FAIL]") {
		write(map[string]any{"type": "result", "subtype": "error", "is_error": true, "session_id": session, "result": "Simulated failure"})
		os.Exit(2)
	}
	if strings.Contains(body, "[LONG]") {
		for i := 0; i < 70; i++ {
			write(map[string]any{"type": "assistant", "session_id": session, "message": map[string]any{"content": []map[string]string{{"type": "text", "text": strings.Repeat("A successful test decision was recorded. ", 100)}}}})
		}
	}
	if strings.Contains(body, "[FILES]") {
		folder := os.Getenv("NIGHTAGENT_RESULTS_DIR")
		if err := os.MkdirAll(folder, 0750); err != nil {
			panic(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "artifact.txt"), []byte("fake step artifact\n"), 0640); err != nil {
			panic(err)
		}
	}
	if strings.Contains(body, "[HTML]") {
		write(map[string]any{"type": "result", "subtype": "success", "session_id": session, "result": "Here is the page.\n\n```html\n<!doctype html>\n<html lang=\"en\"><head><title>Status page</title><style>body{font:16px system-ui;margin:3rem}</style></head><body><h1>Claude made this page</h1><p id=\"script\">Waiting</p><script>document.querySelector('#script').textContent='Script ran';fetch('/api/status').then(()=>document.body.append('API reached'),()=>document.body.append('API blocked'))</script></body></html>\n```\n"})
		return
	}
	write(map[string]any{"type": "result", "subtype": "success", "session_id": session, "result": "## Summary\n\nThe simulated task completed successfully."})
}

// toolWord asks for a tool call: [TOOL:command] succeeds, [TOOLFAIL:command] fails.
var toolWord = regexp.MustCompile(`\[(TOOL|TOOLFAIL):([^\]]+)\]`)

func write(record any) {
	if err := json.NewEncoder(os.Stdout).Encode(record); err != nil {
		panic(err)
	}
}

// writeTools prints a Bash call and its result for each tool word of the
// prompt, in order, as Claude Code's stream-json does. Nothing runs.
func writeTools(session, body string) {
	for i, match := range toolWord.FindAllStringSubmatch(body, -1) {
		id, command, failed := fmt.Sprintf("toolu_fake_%d", i+1), match[2], match[1] == "TOOLFAIL"
		output := "fake output of " + command
		if failed {
			output = "Exit code 1\nfake error of " + command
		}
		use := map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]string{"command": command, "description": "Run " + command}}
		result := map[string]any{"type": "tool_result", "tool_use_id": id, "content": output, "is_error": failed}
		write(map[string]any{"type": "assistant", "session_id": session, "message": map[string]any{"content": []any{use}}})
		write(map[string]any{"type": "user", "session_id": session, "message": map[string]any{"content": []any{result}}})
	}
}
