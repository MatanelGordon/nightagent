package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The files of a release that knew no project in a prompt.
const (
	queueBeforeProjects = `{
  "version": 2,
  "revision": "00000000000000aa",
  "chains": [
    "a"
  ],
  "entries": [
    {
      "id": "0000000000000001",
      "name": "logs.md",
      "chain": "a",
      "title": "Check the logs.",
      "digest": "409481d19b6cc38b4a4c8d518fbc8d81653a05c4d05cdb258d907605b4ebaaa9",
      "bytes": 16,
      "added": "2026-12-20T09:00:00Z",
      "from": "upload",
      "requires_success": false
    },
    {
      "id": "0000000000000002",
      "name": "report.md",
      "chain": "a",
      "title": "Then report.",
      "after": [
        "0000000000000001"
      ],
      "digest": "c758871a82b124e9cbec0965fcedcc2f6c7a7e30d5c770aafd605a0dc31cf3d9",
      "bytes": 13,
      "added": "2026-12-20T09:01:00Z",
      "from": "upload",
      "rerun_of": {
        "run": "2026-12-19_0724",
        "step": "report.md"
      },
      "requires_success": true
    }
  ]
}`
	runBeforeProjects = `{
  "id": "2026-12-19_0724",
  "started": "2026-12-19T07:24:31.207150575Z",
  "finished": "2026-12-19T07:33:02.705504115Z",
  "stop": "0001-01-01T00:00:00Z",
  "cutoff": "0001-01-01T00:00:00Z",
  "paused": false,
  "steps": [
    {
      "name": "logs.md",
      "chain": "a",
      "slug": "logs",
      "status": "done",
      "session": "eda660b8-6a32-4682-a664-b46a9d7d38aa",
      "output_dir": "/tmp/night",
      "harness": "claude",
      "attempts": 1,
      "failures": 0,
      "waits": 0,
      "started": "2026-12-19T07:24:31.502118968Z",
      "finished": "2026-12-19T07:28:02.412047587Z",
      "next": "0001-01-01T00:00:00Z",
      "events": [
        {
          "at": "2026-12-19T07:24:31.207324309Z",
          "status": "queued"
        },
        {
          "at": "2026-12-19T07:28:02.412271729Z",
          "status": "done"
        }
      ],
      "report": "ready",
      "report_next": "0001-01-01T00:00:00Z",
      "report_at": "2026-12-19T07:34:20.218998589Z",
      "options": {},
      "told_output": {
        "dir": "/tmp/night"
      },
      "requires_success": false
    },
    {
      "name": "report.md",
      "chain": "a",
      "slug": "report",
      "status": "failed",
      "harness": "claude",
      "attempts": 1,
      "failures": 1,
      "waits": 0,
      "started": "2026-12-19T07:28:03.502118968Z",
      "finished": "2026-12-19T07:33:02.412047587Z",
      "next": "0001-01-01T00:00:00Z",
      "events": [
        {
          "at": "2026-12-19T07:24:31.207324309Z",
          "status": "queued"
        },
        {
          "at": "2026-12-19T07:33:02.412271729Z",
          "status": "failed",
          "note": "exit status 1"
        }
      ],
      "report": "ready",
      "report_next": "0001-01-01T00:00:00Z",
      "report_at": "2026-12-19T07:34:20.218998589Z",
      "options": {
        "workdir": "/srv/shop",
        "model": "small",
        "extra_args": [
          "--fast"
        ],
        "timeout": "1h",
        "max_retries": 0,
        "skip_report": true,
        "requires_success": true
      },
      "after": [
        "logs.md"
      ],
      "requires_success": true
    }
  ],
  "trigger": "manual"
}`
)

// A queue and a run of the release before are loaded, and saved again with the
// same bytes: the project of a prompt is only in its text.
func TestProjectUpgrade(t *testing.T) {
	s := quietSettings(t, nil)
	const id = "2026-12-19_0724"
	state := filepath.Join(s.folder("results"), id, ".state")
	must(t, os.MkdirAll(state, 0750))
	must(t, os.MkdirAll(filepath.Join(s.folder("responses"), id), 0750))
	write(t, filepath.Join(state, "run.json"), runBeforeProjects)
	write(t, queuePath(s), queueBeforeProjects)
	for entry, text := range map[string]string{"0000000000000001": "Check the logs.\n", "0000000000000002": "Then report.\n"} {
		must(t, os.MkdirAll(filepath.Join(queueDir(s), entry), 0700))
		write(t, filepath.Join(queueDir(s), entry, "prompt.md"), text)
	}
	e := idleEngine(t, s)
	if e.queueFault != nil || len(e.queue.Entries) != 2 || e.getRun(id) == nil {
		t.Fatalf("loaded: %v, %+v, run %v", e.queueFault, e.queue, e.getRun(id))
	}
	same := func(path, want string) {
		t.Helper()
		b, err := os.ReadFile(path)
		must(t, err)
		if string(b) != want {
			t.Errorf("%s changed: %s", path, b)
		}
	}
	must(t, os.Remove(queuePath(s)))
	must(t, os.Remove(e.statePath(id)))
	must(t, writeQueue(s, e.queue))
	locked(e, id, func(r *run) { must(t, e.persist(r)) })
	same(queuePath(s), queueBeforeProjects)
	same(e.statePath(id), runBeforeProjects)
}
