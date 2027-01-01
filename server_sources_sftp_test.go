package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// TestSourcesAPISFTPKeepsTheKeyOut saves an SFTP source through the API and
// then uses it. No part of the private key is in the answers of the API, in
// the settings file or in a log record: they hold only where the key is.
func TestSourcesAPISFTPKeepsTheKeyOut(t *testing.T) {
	got := captureEvents(t)
	public, private := sftpTestKey(t)
	secrets := sftpTestSecrets(t, private)
	keyFile := sftpTestKeyFile(t, private)
	server := startSFTPTestServer(t, public)
	setup, err := sftpConnect(context.Background(), sftpTestTarget(server, keyFile))
	must(t, err)
	must(t, setup.Mkdir("/prompts"))
	sftpTestPut(t, setup, "/prompts/a.md", "first")
	must(t, setup.Close())

	host, port, err := net.SplitHostPort(server.Address)
	must(t, err)
	fields := map[string]any{
		"host": host, "port": json.Number(port), "user": "night", "path": "/prompts", "key_file": keyFile,
		"host_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.HostKey))),
	}
	body := func(change func(map[string]any)) string {
		value := map[string]any{"id": "depot", "kind": "sftp", "name": "Depot", "read_only": true, "fields": fields}
		if change != nil {
			change(value)
		}
		encoded, err := json.Marshal(value)
		must(t, err)
		return string(encoded)
	}
	e := sourcesAPIEngine(t, "")
	var answers []string
	request := func(method, path, body, tag string) (int, map[string]any) {
		t.Helper()
		status, _, decoded, raw := sourceRequest(t, e, method, path, body, tag)
		answers = append(answers, raw)
		return status, decoded
	}

	// The kind is listed with its fields, and none of them is a secret or a password.
	_, list := request(http.MethodGet, "/api/sources", "", "")
	listed, _ := json.Marshal(list["kinds"])
	if !strings.Contains(string(listed), `"sftp"`) || !strings.Contains(string(listed), `"key_file"`) || strings.Contains(string(listed), "password") {
		t.Fatalf("the kinds of the API: %s", listed)
	}

	// A source that may write, or a key in place of its path, is refused, and
	// the answer does not repeat the key.
	for name, wrong := range map[string]string{
		"not read only": body(func(value map[string]any) { value["read_only"] = false }),
		"a pasted key": body(func(value map[string]any) {
			value["fields"] = map[string]any{"host": host, "port": json.Number(port), "user": "night", "path": "/prompts", "key_file": string(private), "host_key": fields["host_key"]}
		}),
	} {
		if status, _ := request(http.MethodPost, "/api/sources/test", wrong, ""); status == http.StatusOK && strings.Contains(answers[len(answers)-1], `"ok":true`) {
			t.Fatalf("%s: the test passed: %s", name, answers[len(answers)-1])
		}
		if status, _ := request(http.MethodPost, "/api/sources", wrong, list["etag"].(string)); status == http.StatusCreated {
			t.Fatalf("%s: the source was saved", name)
		}
	}

	status, tested := request(http.MethodPost, "/api/sources/test", body(nil), "")
	testID, _ := tested["test_id"].(string)
	if status != http.StatusOK || tested["ok"] != true || testID == "" {
		t.Fatalf("the test answered %d: %s", status, answers[len(answers)-1])
	}
	_, list = request(http.MethodGet, "/api/sources", "", "")
	if status, _ := request(http.MethodPost, "/api/sources", sourceBodyWithTestID(t, body(nil), testID), list["etag"].(string)); status != http.StatusCreated {
		t.Fatalf("create answered %d: %s", status, answers[len(answers)-1])
	}
	_, list = request(http.MethodGet, "/api/sources", "", "")
	item := sourceItem(t, list, "depot")
	if saved, _ := item["fields"].(map[string]any); saved["key_file"] != keyFile || item["read_only"] != true {
		t.Fatalf("the saved source: %+v", item)
	}

	// The saved source opens and reads, with the key from its file.
	src, ok := e.sourceNamed("depot")
	if !ok {
		t.Fatal("the saved source is not open")
	}
	entries, err := src.List(context.Background())
	if err != nil || len(entries) != 1 || entries[0].Name != "a.md" {
		t.Fatalf("List = %+v, %v", entries, err)
	}
	if raw, _, err := src.Read(context.Background(), entries[0]); err != nil || string(raw) != "first" {
		t.Fatalf("Read = %q, %v", raw, err)
	}
	request(http.MethodGet, "/api/sources/depot/prompts", "", "")
	request(http.MethodPost, "/api/sources/depot/test", "{}", "")

	stored := string(mustRead(t, e.s.file))
	if !strings.Contains(stored, "kind: sftp") || !strings.Contains(stored, keyFile) {
		t.Fatalf("the settings file:\n%s", stored)
	}
	sftpTestNoKey(t, "the settings file", stored, secrets)
	for _, answer := range answers {
		sftpTestNoKey(t, "an answer of the API", answer, secrets)
	}
	records, err := json.Marshal(got.all())
	must(t, err)
	if len(got.all()) == 0 {
		t.Fatal("no log record was written, so the search of the records proves nothing")
	}
	sftpTestNoKey(t, "the log records", string(records), secrets)
}
