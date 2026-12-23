package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestQueueAPIStub(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	response := queueCall(t, e, "GET", "/api/queue", "")
	if response.Code != http.StatusNotImplemented || !strings.Contains(response.Body.String(), `"code":"not_implemented"`) {
		t.Fatalf("answered %d %s", response.Code, response.Body)
	}
}
