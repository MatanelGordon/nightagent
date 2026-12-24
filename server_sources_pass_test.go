package main

import (
	"encoding/json"
	"net/http"
	"strings"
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

// A secret from the environment goes only to an address that the browser
// cannot choose: none, the saved one, or one from the environment too.
func TestSourcesAPICredentialsRequiredForEnvironmentSecret(t *testing.T) {
	const (
		tokenName    = "NIGHTAGENT_SOURCE_LAB_TOKEN"
		endpointName = "NIGHTAGENT_SOURCE_LAB_ENDPOINT"
		caName       = "NIGHTAGENT_SOURCE_LAB_CA_FILE"
	)
	saved := "sources:\n  - id: lab\n    kind: api-cloud\n    endpoint: saved.example\n    ca_file: saved.pem\n"
	otherKind := "sources:\n  - id: lab\n    kind: api-memory\n    endpoint: saved.example\n"
	for _, c := range []struct {
		name, yaml, fields string
		env                map[string]string
		variable           string // named in the refusal; empty when it is allowed
		testOnly           bool
	}{
		{name: "changed endpoint", yaml: saved, fields: `{"endpoint":"changed.example","ca_file":"saved.pem"}`, variable: endpointName},
		{name: "changed CA file", yaml: saved, fields: `{"endpoint":"saved.example","ca_file":"changed.pem"}`, variable: caName},
		{name: "nothing changed", yaml: saved, fields: `{"endpoint":"saved.example","ca_file":"saved.pem"}`},
		{name: "no endpoint", yaml: saved, fields: `{"endpoint":"","ca_file":""}`},
		{name: "new source", fields: `{"endpoint":"typed.example"}`, variable: endpointName},
		{name: "new source with a CA file", fields: `{"ca_file":"typed.pem"}`, variable: caName},
		{name: "new source without an endpoint", fields: `{}`},
		{name: "new source with the endpoint of the environment", fields: `{"endpoint":"typed.example"}`, env: map[string]string{endpointName: "environment.example"}},
		{name: "changed kind", yaml: otherKind, fields: `{"endpoint":"saved.example"}`, variable: endpointName, testOnly: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(tokenName, "environment-secret")
			for name, value := range c.env {
				t.Setenv(name, value)
			}
			e := sourcesAPIEngine(t, c.yaml)
			_, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
			method, target := http.MethodPost, "/api/sources"
			if c.yaml != "" {
				method, target = http.MethodPut, "/api/sources/lab"
			}
			body := `{"id":"lab","kind":"api-cloud","fields":` + c.fields + `}`
			refused := func(what string, status int, answer map[string]any) {
				t.Helper()
				message, _ := answer["error"].(string)
				if status != http.StatusConflict || answer["code"] != "credentials_required" || !strings.Contains(message, c.variable) {
					t.Errorf("%s = %d, %v, want a refusal that names %s", what, status, answer, c.variable)
				}
			}
			if c.variable == "" {
				body = testSourceBody(t, e, body)
				if status, _, _, raw := sourceRequest(t, e, method, target, body, list["etag"].(string)); status >= 300 {
					t.Fatalf("save = %d: %s", status, raw)
				}
				return
			}
			status, _, answer, _ := sourceRequest(t, e, http.MethodPost, "/api/sources/test", body, "")
			refused("test", status, answer)
			if !c.testOnly {
				status, _, answer, _ = sourceRequest(t, e, method, target, body, list["etag"].(string))
				refused("save", status, answer)
			}
		})
	}
}

func TestSourcesAPICredentialsRequiredAfterRemoval(t *testing.T) {
	t.Setenv("NIGHTAGENT_SOURCE_LAB_TOKEN", "environment-secret")
	e := sourcesAPIEngine(t, "sources:\n  - id: lab\n    kind: api-cloud\n    endpoint: saved.example\n")
	_, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
	status, _, removed, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", `{}`, list["etag"].(string))
	if status != http.StatusOK {
		t.Fatalf("remove = %d: %s", status, raw)
	}
	body := `{"id":"lab","kind":"api-cloud","fields":{"endpoint":"typed.example"}}`
	status, _, answer, _ := sourceRequest(t, e, http.MethodPost, "/api/sources/test", body, "")
	if status != http.StatusConflict || answer["code"] != "credentials_required" {
		t.Errorf("test after removal = %d, %v", status, answer)
	}
	status, _, answer, _ = sourceRequest(t, e, http.MethodPost, "/api/sources", body, removed["etag"].(string))
	if status != http.StatusConflict || answer["code"] != "credentials_required" {
		t.Errorf("create after removal = %d, %v", status, answer)
	}
}
