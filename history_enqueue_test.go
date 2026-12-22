package main

import "testing"

// TestHistoryEnqueueStub: until work package H4 builds Put back, its route answers 501.
func TestHistoryEnqueueStub(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	if response, answer := historyCall(t, e, "POST", "/api/history/enqueue", `{"items":[]}`); response.Code != 501 || answer["code"] != "not_implemented" {
		t.Fatalf("POST /api/history/enqueue answered %d %s", response.Code, response.Body)
	}
}
