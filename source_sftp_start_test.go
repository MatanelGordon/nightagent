package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// TestSFTPStartKeepsTheKeyOut takes a prompt of an SFTP source through a
// start: the listing, the read and the run that is made of it. No piece of
// the private key is in the answer of the API or in a log record,
// in whatever form the source might have written it.
func TestSFTPStartKeepsTheKeyOut(t *testing.T) {
	got := captureEvents(t)
	public, private := sftpTestKey(t)
	secrets := sftpTestSecrets(t, private)
	keyFile := sftpTestKeyFile(t, private)
	server := startSFTPTestServer(t, public)
	setup, err := sftpConnect(context.Background(), sftpTestTarget(server, keyFile))
	must(t, err)
	must(t, setup.Mkdir("/prompts"))
	sftpTestPut(t, setup, "/prompts/1a-work.md", "Work")
	must(t, setup.Close())

	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
	src := sftpTestSource(t, server, keyFile, "/prompts", 5*time.Second)
	e := withSources(t, s, src)
	status, answer := postRuns(t, e, `{"source":"drop","file":"1a-work.md"}`)
	if status != http.StatusCreated {
		t.Fatalf("the start answered %d: %v", status, answer)
	}
	r := directRun(t, e, answer)
	if step := r.Steps[0]; step.Source != "drop" || step.File != "1a-work.md" {
		t.Fatalf("the step = %+v", step)
	}
	if server.SignIns.Load() == 0 {
		t.Fatal("the start did not sign in at the server, so it proves nothing")
	}

	answered, err := json.Marshal(answer)
	must(t, err)
	sftpTestNoKey(t, "the answer of the start", string(answered), secrets)
	if len(got.all()) == 0 {
		t.Fatal("no log record was written, so the search of the records proves nothing")
	}
	records, err := json.Marshal(got.all())
	must(t, err)
	sftpTestNoKey(t, "the log records", string(records), secrets)
}
