package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var _ = registerEventLines(
	"prompt.files_refused warn file why path? limit? source?",
	"prompt.context_unavailable warn file project? why?",
)

func init() {
	for _, name := range []string{"prompt.files_refused", "prompt.context_unavailable"} {
		newerThanNight[name] = true
	}
}

var _ = addEventCases(
	eventCase{event: "prompt.files_refused", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		scheduleFile(t, s, "waiting.md", "Waiting")
		root := promptFilesPath(s, "waiting.md")
		must(t, os.Mkdir(root, 0750))
		must(t, os.Symlink("/", filepath.Join(root, "link")))
		e := idleEngine(t, s)
		response, answer := queuePost(t, e, `{"file":"waiting.md","new_chain":true}`)
		fields, _ := answer["fields"].(map[string]any)
		reason, _ := fields["files"].(string)
		if response.Code != 422 || answer["code"] != "invalid_files" || !strings.Contains(reason, "link") || !strings.Contains(reason, "symbolic links") || len(got.named("prompt.files_refused")) != 1 {
			t.Fatalf("refusal: %d %v, events %+v", response.Code, answer, got.all())
		}
		if body, err := os.ReadFile(filepath.Join(s.folder("inbox"), "waiting.md")); err != nil || string(body) != "Waiting" {
			t.Fatalf("refusal lost the waiting prompt: %q, %v", body, err)
		}
	}},
	eventCase{event: "prompt.context_unavailable", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		path := contextFolder(s)
		must(t, os.RemoveAll(path))
		write(t, path, "not a folder")
		(&engine{s: s}).prepareContext()
		if found := got.named("prompt.context_unavailable"); len(found) != 1 || found[0].Data["file"] != path {
			t.Fatalf("events: %+v", got.all())
		}
	}},
)
