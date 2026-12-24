package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func uiLogCall(t *testing.T, e *engine, body string, change func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/logs/ui", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if change != nil {
		change(request)
	}
	response := httptest.NewRecorder()
	e.handler().ServeHTTP(response, request)
	return response
}

func resetUILogLimit(t *testing.T, now func() time.Time) {
	t.Helper()
	previous := uiLogRequests
	uiLogRequests = newUILogLimiter(now)
	t.Cleanup(func() { uiLogRequests = previous })
}

func TestUILogEndpoint(t *testing.T) {
	resetUILogLimit(t, time.Now)
	e, _, _ := logsFixture(t, "", func(c config) {
		c["report"]["token"] = "endpoint-secret-value"
	})
	got := captureEvents(t)
	boundary := strings.Repeat("x", 495) + "endpoint-secret-value"
	body := `{"entries":[` +
		`{"event":"ui.error","message":"` + boundary + `","page":"https://example.com/app#runs/one?token=endpoint-secret-value","detail":"detail endpoint-secret-value"},` +
		`{"event":"ui.request_failed","message":"request failed","method":"TOO-LONG-METHOD","path":"/api/runs?prompt=private#part","status":503,"page":"#runs"},` +
		`{"event":"ui.notice","message":"notice","page":"#settings","detail":"try again"}` +
		`]}`
	response := uiLogCall(t, e, body, nil)
	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("answered %d %s", response.Code, response.Body)
	}
	for _, event := range []string{"ui.error", "ui.request_failed", "ui.notice"} {
		if records := got.named(event); len(records) != 1 {
			t.Fatalf("%s records: %d", event, len(records))
		}
	}
	errorRecord := got.named("ui.error")[0]
	hidden := errorRecord.Message + fieldText(errorRecord.Data["detail"]) + fieldText(errorRecord.Data["err"])
	if errorRecord.Data["page"] != "#runs/one" || strings.Contains(hidden, "endpoint-secret-value") || strings.Contains(hidden, "endp") {
		t.Fatalf("ui.error was not cut and scrubbed: %+v", errorRecord)
	}
	failed := got.named("ui.request_failed")[0]
	if method := fieldText(failed.Data["method"]); len([]rune(method)) != 10 || !strings.HasPrefix(method, "TOO-LONG-") || failed.Data["path"] != "/api/runs" || !same(failed.Data["status"], 503) {
		t.Fatalf("ui.request_failed fields: %+v", failed.Data)
	}

	long := func(n int) string { return strings.Repeat("é", n) }
	response = uiLogCall(t, e, `{"entries":[{"event":"ui.notice","message":"`+long(501)+`","page":"#`+long(220)+`","detail":"`+long(2100)+`"}]}`, nil)
	if response.Code != http.StatusNoContent {
		t.Fatalf("long fields answered %d %s", response.Code, response.Body)
	}
	record := got.named("ui.notice")[1]
	if len([]rune(fieldText(record.Data["err"]))) != 500 || len([]rune(fieldText(record.Data["page"]))) != 200 || len([]rune(fieldText(record.Data["detail"]))) != 2000 {
		t.Fatalf("fields were not cut: %+v", record.Data)
	}

	bad := []string{
		`{}`,
		`{"entries":[]}`,
		`{"entries":[{"event":"ui.unknown","message":"x"}]}`,
		`{"entries":[{"event":"ui.error","message":"x","token":"private"}]}`,
		`{"entries":[{"event":"ui.request_failed","message":"x","method":"GET","path":"/api/status","page":"#runs"}]}`,
		`{"entries":[{"event":"ui.notice","message":"x","page":"#runs","method":"GET"}]}`,
		`{"entries":[{"event":"ui.notice","message":3}]}`,
		`{"entries":[{"event":"ui.notice","message":null}]}`,
		`{"entries":[{"event":"ui.notice","message":"x"}],"extra":true}`,
	}
	for _, input := range bad {
		if reply := uiLogCall(t, e, input, nil); reply.Code != http.StatusBadRequest {
			t.Errorf("%s answered %d %s", input, reply.Code, reply.Body)
		}
	}
	entries := strings.Repeat(`{"event":"ui.notice","message":"x"},`, 20) + `{"event":"ui.notice","message":"x"}`
	if reply := uiLogCall(t, e, `{"entries":[`+entries+`]}`, nil); reply.Code != http.StatusBadRequest {
		t.Errorf("21 entries answered %d %s", reply.Code, reply.Body)
	}
	large, err := json.Marshal(map[string]any{"entries": []map[string]string{{"event": "ui.notice", "message": strings.Repeat("x", 65<<10)}}})
	must(t, err)
	if reply := uiLogCall(t, e, string(large), nil); reply.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("large body answered %d %s", reply.Code, reply.Body)
	}
}

func TestUILogAccess(t *testing.T) {
	resetUILogLimit(t, time.Now)
	e, _, _ := logsFixture(t, "", func(c config) {
		c["server"]["username"] = "operator"
		c["server"]["password"] = "a long password"
	})
	body := `{"entries":[{"event":"ui.notice","message":"failed","page":"#runs"}]}`
	if response := uiLogCall(t, e, body, nil); response.Code != http.StatusUnauthorized {
		t.Fatalf("without login: %d %s", response.Code, response.Body)
	}
	login := func(request *http.Request) { request.SetBasicAuth("operator", "a long password") }
	if response := uiLogCall(t, e, body, login); response.Code != http.StatusNoContent {
		t.Fatalf("with login: %d %s", response.Code, response.Body)
	}
	crossSite := func(request *http.Request) {
		login(request)
		request.Header.Set("Sec-Fetch-Site", "cross-site")
	}
	if response := uiLogCall(t, e, body, crossSite); response.Code != http.StatusForbidden {
		t.Fatalf("cross-site: %d %s", response.Code, response.Body)
	}
}

func TestUILogRateLimit(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	resetUILogLimit(t, func() time.Time { return now })
	e, _, _ := logsFixture(t, "", nil)
	body := `{"entries":[{"event":"ui.notice","message":"failed","page":"#runs"}]}`
	for i := 0; i < 30; i++ {
		if response := uiLogCall(t, e, body, nil); response.Code != http.StatusNoContent {
			t.Fatalf("request %d answered %d %s", i+1, response.Code, response.Body)
		}
	}
	response := uiLogCall(t, e, body, nil)
	if response.Code != http.StatusTooManyRequests || response.Header().Get("Retry-After") == "" || !strings.Contains(response.Body.String(), `"code":"rate_limited"`) {
		t.Fatalf("limited request: %d %v %s", response.Code, response.Header(), response.Body)
	}
	now = now.Add(time.Minute)
	if response := uiLogCall(t, e, body, nil); response.Code != http.StatusNoContent {
		t.Fatalf("after a minute: %d %s", response.Code, response.Body)
	}
}
