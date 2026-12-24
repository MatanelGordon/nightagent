package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

const secretSources = `sources:
  - id: lab
    kind: api-memory
    endpoint: lab.example
    token: hunter2
`

// Whoever sees the tag and knows all but the secret must not be able to try
// secrets against it. So it is no digest that can be made from the settings.
func TestSourcesETagHidesSecrets(t *testing.T) {
	e := sourcesAPIEngine(t, secretSources)
	status, header, list, raw := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
	if status != http.StatusOK || strings.Contains(raw, "hunter2") {
		t.Fatalf("list answered %d: %s", status, raw)
	}
	tag := strings.Trim(list["etag"].(string), `"`)
	if strings.Trim(header.Get("ETag"), `"`) != tag || len(tag) < 32 {
		t.Fatalf("tag = %q, header %q", tag, header.Get("ETag"))
	}
	config, _ := e.s.sourceNamed("lab")
	for _, value := range []any{e.pending.storedSources, e.pending.storedSources[0], e.pending.sources, config, config.Fields} {
		encoded, err := json.Marshal(value)
		must(t, err)
		if sum := sha256.Sum256(encoded); strings.Contains(raw, hex.EncodeToString(sum[:])) {
			t.Fatalf("the answer has the digest of %T", value)
		}
	}
	if again := sourcesETag(e.pending); strings.Trim(again, `"`) != tag {
		t.Fatalf("the tag changes by itself: %s", again)
	}
	// Another process cannot make the same tag.
	saved := sourcesETagKey
	t.Cleanup(func() { sourcesETagKey = saved })
	sourcesETagKey = newSourcesETagKey()
	if strings.Trim(sourcesETag(e.pending), `"`) == tag {
		t.Fatal("the tag depends on the settings alone")
	}
	if status, _, _, _ = sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", `{}`, list["etag"].(string)); status != http.StatusPreconditionFailed {
		t.Fatalf("a tag from before a restart gave %d", status)
	}
}

func TestSourcesETagFollowsTheFile(t *testing.T) {
	e := sourcesAPIEngine(t, secretSources)
	before := sourcesTag(t, e)
	must(t, os.WriteFile(e.s.file, []byte(strings.Replace(secretSources, "hunter2", "hunter3", 1)), 0600))
	edited, err := loadSettings(e.s.file)
	must(t, err)
	if sourcesETag(edited) == before {
		t.Fatal("a changed secret keeps the tag")
	}
}
