package main

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func sourceBodyWithTestID(t *testing.T, body, testID string) string {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal([]byte(body), &value); err != nil {
		t.Fatal(err)
	}
	value["test_id"] = testID
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func testSourceBody(t *testing.T, e *engine, body string) string {
	t.Helper()
	status, _, answer, raw := sourceRequest(t, e, http.MethodPost, "/api/sources/test", body, "")
	testID, _ := answer["test_id"].(string)
	if status != http.StatusOK || answer["ok"] != true || testID == "" {
		t.Fatalf("source test answered %d: %s", status, raw)
	}
	return sourceBodyWithTestID(t, body, testID)
}

func TestSourcesAPITestPassRequired(t *testing.T) {
	e := sourcesAPIEngine(t, "")
	status, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
	if status != http.StatusOK {
		t.Fatalf("list answered %d", status)
	}
	tag, _ := list["etag"].(string)
	if list["saved_in"] != e.s.file {
		t.Fatalf("saved_in = %v, want %s", list["saved_in"], e.s.file)
	}
	body := `{"id":"remote","kind":"api-memory","fields":{"endpoint":"remote.example","token":"new-secret"}}`
	status, _, answer, _ := sourceRequest(t, e, http.MethodPost, "/api/sources", body, tag)
	if status != http.StatusConflict || answer["code"] != "source_test_required" {
		t.Fatalf("untested create = %d, %v", status, answer)
	}

	tested := testSourceBody(t, e, body)
	var testedValue map[string]any
	if err := json.Unmarshal([]byte(tested), &testedValue); err != nil {
		t.Fatal(err)
	}
	testID := testedValue["test_id"].(string)
	mismatch := sourceBodyWithTestID(t, `{"id":"remote","kind":"api-memory","fields":{"endpoint":"other.example","token":"new-secret"}}`, testID)
	status, _, answer, _ = sourceRequest(t, e, http.MethodPost, "/api/sources", mismatch, tag)
	if status != http.StatusConflict || answer["code"] != "source_test_required" {
		t.Fatalf("mismatched pass = %d, %v", status, answer)
	}

	now := sourceTestNow
	base := now()
	sourceTestNow = func() time.Time { return base.Add(sourceTestTTL) }
	t.Cleanup(func() { sourceTestNow = now })
	status, _, answer, _ = sourceRequest(t, e, http.MethodPost, "/api/sources", tested, tag)
	if status != http.StatusConflict || answer["code"] != "source_test_required" {
		t.Fatalf("expired pass = %d, %v", status, answer)
	}
	sourceTestNow = now

	tested = testSourceBody(t, e, body)
	status, _, created, raw := sourceRequest(t, e, http.MethodPost, "/api/sources", tested, tag)
	if status != http.StatusCreated {
		t.Fatalf("tested create = %d: %s", status, raw)
	}
	newTag := created["etag"].(string)
	status, _, removed, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/remote", `{}`, newTag)
	if status != http.StatusOK {
		t.Fatalf("remove = %d: %s", status, raw)
	}
	status, _, answer, _ = sourceRequest(t, e, http.MethodPost, "/api/sources", tested, removed["etag"].(string))
	if status != http.StatusConflict || answer["code"] != "source_test_required" {
		t.Fatalf("replayed pass = %d, %v", status, answer)
	}
}

func TestSourcesAPICredentialsRequiredForEnvironmentSecret(t *testing.T) {
	t.Setenv("NIGHTAGENT_SOURCE_LAB_TOKEN", "environment-secret")
	e := sourcesAPIEngine(t, `sources:
  - id: lab
    kind: api-memory
    endpoint: saved.example
`)
	body := `{"id":"lab","kind":"api-memory","fields":{"endpoint":"changed.example"}}`
	status, _, answer, _ := sourceRequest(t, e, http.MethodPost, "/api/sources/test", body, "")
	if status != http.StatusConflict || answer["code"] != "credentials_required" {
		t.Fatalf("forwarded environment credentials = %d, %v", status, answer)
	}
}
