package main

import (
	"testing"
	"time"
)

var _ = registerEventLines(
	"ui.error error folds page detail?",
	"ui.request_failed warn folds method path status page",
	"ui.notice warn folds page detail?",
)

var _ = addEventCases(
	eventCase{event: "ui.error", cause: emitUIEvents},
	eventCase{event: "ui.request_failed", cause: emitUIEvents},
	eventCase{event: "ui.notice", cause: emitUIEvents},
)

func emitUIEvents(t *testing.T, _ *capturedEvents) {
	resetUILogLimit(t, timeNow)
	e, _, _ := logsFixture(t, "", nil)
	body := `{"entries":[{"event":"ui.error","message":"uncaught","page":"#runs"},{"event":"ui.request_failed","message":"failed","method":"GET","path":"/api/status","status":500,"page":"#runs"},{"event":"ui.notice","message":"notice","page":"#runs"}]}`
	if response := uiLogCall(t, e, body, nil); response.Code != 204 {
		t.Fatalf("UI log answered %d %s", response.Code, response.Body)
	}
}

func timeNow() time.Time { return time.Now() }
