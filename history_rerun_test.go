package main

import "testing"

// TestHistoryRunStub: until work package H3 builds Run again, its route answers 501.
func TestHistoryRunStub(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	if response, answer := historyCall(t, e, "POST", "/api/history/run", `{"items":[]}`); response.Code != 501 || answer["code"] != "not_implemented" {
		t.Fatalf("POST /api/history/run answered %d %s", response.Code, response.Body)
	}
}
