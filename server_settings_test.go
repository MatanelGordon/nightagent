package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// settingsTag reads the settings and returns their tag.
func settingsTag(t *testing.T, e *engine) string {
	t.Helper()
	status, header, answer, raw := modelRequest(t, e, http.MethodGet, "/api/settings", "", "")
	tag := header.Get("ETag")
	if status != http.StatusOK || tag == "" || answer["etag"] != tag {
		t.Fatalf("settings answered %d with the tag %q: %s", status, tag, raw)
	}
	return tag
}

func TestSettingsSaveNeedsTheLatestTag(t *testing.T) {
	e := modelsAPIEngine(t, "budget:\n  max_retries: 3\n")
	read := settingsTag(t, e)
	status, header, answer, raw := modelRequest(t, e, http.MethodPut, "/api/settings", `{"budget":{"max_retries":4}}`, read)
	saved := header.Get("ETag")
	if status != http.StatusOK || saved == "" || saved == read || answer["etag"] != saved || saved != settingsTag(t, e) {
		t.Fatalf("save answered %d with the tag %q after %q: %s", status, saved, read, raw)
	}

	before, err := os.ReadFile(e.s.file)
	must(t, err)
	refused := func(name, tag string, status int, code string) {
		t.Helper()
		got, _, answer, raw := modelRequest(t, e, http.MethodPut, "/api/settings", `{"budget":{"max_retries":9}}`, tag)
		message, _ := answer["error"].(string)
		if got != status || answer["code"] != code || message == "" {
			t.Fatalf("%s: the save answered %d: %s", name, got, raw)
		}
		after, err := os.ReadFile(e.s.file)
		must(t, err)
		if string(after) != string(before) || e.pending.integer("budget", "max_retries") != 4 || settingsTag(t, e) != saved {
			t.Fatalf("%s: a refused save changed the settings", name)
		}
	}
	refused("old", read, http.StatusPreconditionFailed, "settings_changed")
	refused("weak", "W/"+saved, http.StatusBadRequest, "invalid_request")
	refused("list", saved+", "+read, http.StatusBadRequest, "invalid_request")

	// A script that sends no tag saves as before.
	if status, _, _, raw = modelRequest(t, e, http.MethodPut, "/api/settings", `{"budget":{"max_retries":5}}`, ""); status != http.StatusOK {
		t.Fatalf("a save without If-Match answered %d: %s", status, raw)
	}
}

func TestSettingsSavesWithOneTagDoNotOverwriteEachOther(t *testing.T) {
	e := modelsAPIEngine(t, "budget:\n  max_retries: 3\n")
	tag := settingsTag(t, e)
	var group sync.WaitGroup
	bodies := []string{`{"budget":{"max_retries":4}}`, `{"budget":{"max_retries":5}}`, `{"schedule":{"start":"18:00"}}`, `{"schedule":{"start":"19:00"}}`}
	codes := make([]int, len(bodies))
	for i, body := range bodies {
		group.Add(1)
		go func() {
			defer group.Done()
			codes[i] = send(e, http.MethodPut, "/api/settings", body, func(r *http.Request) { r.Header.Set("If-Match", tag) }).Code
		}()
	}
	group.Wait()
	count := map[int]int{}
	for _, code := range codes {
		count[code]++
	}
	if count[http.StatusOK] != 1 || count[http.StatusPreconditionFailed] != len(bodies)-1 {
		t.Fatalf("the saves answered %v", codes)
	}
}

// The service makes its handler once, before the first request. A test makes
// one for each request, so it must be safe to make one while a save runs.
func TestSettingsAreSavedWhileAHandlerIsMade(t *testing.T) {
	e := modelsAPIEngine(t, "budget:\n  max_retries: 3\n")
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for { // A handler first, then the check: one is made even when the saves end early.
			e.handler()
			select {
			case <-stop:
				return
			default:
			}
		}
	}()
	for retries := 4; retries < 14; retries++ {
		if answer := send(e, http.MethodPut, "/api/settings", fmt.Sprintf(`{"budget":{"max_retries":%d}}`, retries), nil); answer.Code != http.StatusOK {
			t.Errorf("the save of %d answered %d: %s", retries, answer.Code, answer.Body.String())
		}
	}
	close(stop)
	<-stopped
	if got := e.pending.integer("budget", "max_retries"); got != 13 {
		t.Fatalf("max_retries = %d after the saves", got)
	}
}

func TestSettingsTagCoversWhatThePageChanges(t *testing.T) {
	load := func(text string) *settings {
		t.Helper()
		file := filepath.Join(t.TempDir(), "nightagent.yaml")
		write(t, file, text)
		s, err := loadSettings(file)
		must(t, err)
		return s
	}
	const login = "server:\n  username: night\n  password: "
	for _, test := range []struct {
		name, before, after string
		changes             bool
	}{
		{"schedule", "", "schedule:\n  days: []\n", true},
		{"by name", "", "folders:\n  schedule_by_name: false\n", true},
		{"reports", "", "report:\n  parallel: 3\n", true},
		{"password", login + "hunter2\n", login + "hunter3\n", true},
		{"built-in model", "", "report:\n  url: http://model.example\n  model: qwen\n  token: hunter2\n", false},
		{"model", "", "models:\n  - id: lab\n    kind: openai\n    name: Lab\n    url: http://lab.example\n    model: qwen\n    uses: [report]\n", false},
		{"access token", "", "mcp:\n  read_token_sha256: " + strings.Repeat("ab", 32) + "\n", false},
		{"MCP", "", "mcp:\n  enabled: true\n", true},
		{"source", "", "sources:\n  - id: default\n    priority: 40\n", false},
	} {
		if changed := settingsETag(load(test.before)) != settingsETag(load(test.after)); changed != test.changes {
			t.Errorf("%s: the tag changed = %t, want %t", test.name, changed, test.changes)
		}
	}
}

// As for the sources: whoever sees the tag and knows all but the secret must
// not be able to try secrets against it.
func TestSettingsTagHidesSecrets(t *testing.T) {
	e := modelsAPIEngine(t, "server:\n  username: night\n  password: hunter2\n")
	answer := send(e, http.MethodGet, "/api/settings", "", func(r *http.Request) { r.SetBasicAuth("night", "hunter2") })
	raw := answer.Body.String()
	if answer.Code != http.StatusOK || strings.Contains(raw, "hunter2") {
		t.Fatalf("settings answered %d: %s", answer.Code, raw)
	}
	for _, value := range []any{e.pending.stored, e.pending.values, e.pending.stored["server"], "hunter2"} {
		encoded, err := json.Marshal(value)
		must(t, err)
		if sum := sha256.Sum256(encoded); strings.Contains(raw, hex.EncodeToString(sum[:])) {
			t.Fatalf("the answer has the digest of %T", value)
		}
	}
	// Another process cannot make the same tag.
	key := settingsETagKey
	t.Cleanup(func() { settingsETagKey = key })
	settingsETagKey = newModelsETagKey()
	if settingsETag(e.pending) == answer.Header().Get("ETag") {
		t.Fatal("the tag depends on the settings alone")
	}
}
