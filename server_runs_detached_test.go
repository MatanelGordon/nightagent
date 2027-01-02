package main

import (
	"net/http"
	"testing"
	"time"
)

func TestRunImmediatelyKeepsQueuedRerunDetachment(t *testing.T) {
	for _, test := range []struct {
		name             string
		originalDetached bool
		afterQueue       func(*testing.T, *engine)
	}{
		{
			name: "source removed after queueing",
			afterQueue: func(t *testing.T, e *engine) {
				status, _, _, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", removalBody("keep", e.queue.Revision), sourcesTag(t, e))
				if status != http.StatusOK {
					t.Fatalf("source removal answered %d: %s", status, raw)
				}
			},
		},
		{
			name: "source removed and added again",
			afterQueue: func(t *testing.T, e *engine) {
				status, _, _, raw := sourceRequest(t, e, http.MethodDelete, "/api/sources/lab", removalBody("keep", e.queue.Revision), sourcesTag(t, e))
				if status != http.StatusOK {
					t.Fatalf("source removal answered %d: %s", status, raw)
				}
				installSource(e, newMemorySource(sourceConfig{ID: "lab", Kind: "api-memory", Enabled: true}))
			},
		},
		{name: "original step detached", originalDetached: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			e, _ := remoteQueueEngine(t)
			original := labRun(t, e)
			e.mu.Lock()
			original.Steps[0].Status = "done"
			original.Steps[0].Finished = time.Now()
			original.Steps[0].Detached = test.originalDetached
			original.Finished = time.Now()
			must(t, e.persist(original))
			e.mu.Unlock()

			answer := send(e, http.MethodPost, "/api/queue", `{"history":{"run":"`+original.ID+`","step":"running.md"},"new_chain":true}`, nil)
			if answer.Code != http.StatusCreated || len(e.queue.Entries) != 1 {
				t.Fatalf("queue answered %d: %s", answer.Code, answer.Body.String())
			}
			if test.afterQueue != nil {
				test.afterQueue(t, e)
			}
			r, err := triggered(e, "manual")
			must(t, err)
			if len(r.Steps) != 1 || !r.Steps[0].Detached {
				t.Fatalf("queued rerun step = %+v", r.Steps)
			}
		})
	}
}
