package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func urlWithUser(t *testing.T, raw, user string) string {
	t.Helper()
	parsed, err := url.Parse(raw)
	must(t, err)
	parsed.User = url.User(user)
	return parsed.String()
}

func TestModelURLUserInfoAPI(t *testing.T) {
	const message = "Enter the token in its own field, not in the URL."
	const user = "url-user-value-1793"
	legacyURL := urlWithUser(t, "http://legacy-user.example/v1", user)
	legacy := modelCredentialEngine(t, defaultModelID, legacyURL)
	status, _, settings, raw := modelRequest(t, legacy, http.MethodGet, "/api/settings", "", "")
	settingsJSON := settings["values"].(map[string]any)["report"].(map[string]any)
	if status != http.StatusOK || settingsJSON["url"] != "http://…@legacy-user.example/v1" || strings.Contains(raw, user) {
		t.Fatalf("settings exposed a username-only URL: %d %s", status, raw)
	}
	status, _, listed, raw := modelRequest(t, legacy, http.MethodGet, "/api/models", "", "")
	item := modelResponseItem(t, listed["items"], defaultModelID)
	publicURL := item["fields"].(map[string]any)["url"].(string)
	if status != http.StatusOK || publicURL != "http://…@legacy-user.example/v1" || strings.Contains(raw, user) {
		t.Fatalf("username-only URL was not hidden: %d %s", status, raw)
	}

	unsafeURL := urlWithUser(t, "http://new-user.example", "new-url-user-value-2804")
	body := `{"id":"new-model","kind":"openai","name":"New","uses":[],"fields":{"url":"` + unsafeURL + `","model":"new"}}`
	status, _, answer, _ := modelRequest(t, legacy, http.MethodPost, "/api/models/test", body, "")
	fields, _ := answer["fields"].(map[string]any)
	if status != http.StatusUnprocessableEntity || answer["error"] != message || fields["fields.url"] != message {
		t.Fatalf("new username-only model URL = %d, %v", status, answer)
	}
	status, _, answer, _ = modelRequest(t, legacy, http.MethodPut, "/api/settings", `{"report":{"url":"`+unsafeURL+`"}}`, "")
	fields, _ = answer["fields"].(map[string]any)
	if status != http.StatusUnprocessableEntity || answer["error"] != message || fields["report.url"] != message {
		t.Fatalf("new username-only settings URL = %d, %v", status, answer)
	}

	update := `{"id":"default","kind":"openai","name":"Default model","uses":["report","logs"],"fields":{"url":"` + publicURL + `","model":"saved-model","token":"` + maskedSecret + `"}}`
	status, _, _, raw = modelRequest(t, legacy, http.MethodPut, "/api/models/default", update, listed["etag"].(string))
	if status != http.StatusOK || legacy.pending.str("report", "url") != legacyURL {
		t.Fatalf("redacted username-only URL was not retained: %d %s", status, raw)
	}

	got := captureEvents(t)
	status, _, _, raw = modelRequest(t, legacy, http.MethodPut, "/api/settings", `{"report":{"url":"http://clean-user.example","token":"replacement-value"}}`, "")
	if status != http.StatusOK {
		t.Fatalf("replace username-only URL = %d: %s", status, raw)
	}
	encoded, err := json.Marshal(got.named("settings.changed"))
	must(t, err)
	if strings.Contains(string(encoded), user) || !strings.Contains(string(encoded), "http://…@legacy-user.example/v1") {
		t.Fatalf("settings event exposed user information: %s", encoded)
	}
}
