package main

import (
	"net/http"
	"testing"
)

func TestPromptFilesAPIStub(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	for _, typ := range []string{"application/json", "application/octet-stream-other", "text/plain"} {
		reply := send(e, "PUT", "/api/prompts/one.md/files/item", "", func(req *http.Request) {
			req.Header.Set("Content-Type", typ)
		})
		if reply.Code != http.StatusUnsupportedMediaType {
			t.Errorf("PUT with %q returned %d", typ, reply.Code)
		}
	}
	for _, test := range []struct {
		method string
		path   string
		type_  string
	}{
		{http.MethodGet, "/api/prompts/one.md/files", ""},
		{http.MethodPut, "/api/prompts/one.md/files/data.txt", "application/octet-stream"},
		{http.MethodGet, "/api/queue/0000000000000001/files", ""},
		{http.MethodGet, "/api/history/run/step.md/files", ""},
	} {
		response := send(e, test.method, test.path, "bytes", func(req *http.Request) {
			if test.type_ != "" {
				req.Header.Set("Content-Type", test.type_)
			}
		})
		answer := queueJSON(t, response)
		if response.Code != http.StatusNotImplemented || answer["code"] != "not_implemented" {
			t.Errorf("%s %s answered %d: %s", test.method, test.path, response.Code, response.Body)
		}
	}
}
