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

	// The kind is listed with its fields. Only the password is a secret: the
	// key fields say where the key is.
	_, list := request(http.MethodGet, "/api/sources", "", "")
	listed, _ := json.Marshal(list["kinds"])
	if !strings.Contains(string(listed), `"sftp"`) || !strings.Contains(string(listed), `"key_file"`) {
		t.Fatalf("the kinds of the API: %s", listed)
	}
	for _, kind := range list["kinds"].([]any) {
		if view := kind.(map[string]any); view["name"] == "sftp" {
			for _, field := range view["fields"].([]any) {
				if item := field.(map[string]any); (item["secret"] == true) != (item["key"] == "password") {
					t.Fatalf("the field %v of the kind: secret = %v", item["key"], item["secret"])
				}
			}
		}
	}

	// A claim mode that does not exist, or a key in place of its path, is refused, and
	// the answer does not repeat the key.
	for name, wrong := range map[string]string{
		"an unknown claim mode": body(func(value map[string]any) {
			value["fields"] = map[string]any{"host": host, "port": json.Number(port), "user": "night", "path": "/prompts", "key_file": keyFile, "host_key": fields["host_key"], "claim_mode": "sometimes"}
		}),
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

// TestSourcesAPISFTPKeepsThePasswordOut saves an SFTP source that signs in
// with a password. The API answers only with the mask, and no answer, log
// record or error holds the password. The settings file holds it as it holds
// the secret of an S3 source, unless it comes from the environment.
func TestSourcesAPISFTPKeepsThePasswordOut(t *testing.T) {
	got := captureEvents(t)
	password, wrong := sftpAuthTestPassword(t), sftpAuthTestPassword(t)
	server := startSFTPAuthTestServer(t, password)
	host, port, err := net.SplitHostPort(server.Address)
	must(t, err)
	body := func(secret string, change func(map[string]any)) string {
		fields := map[string]any{
			"host": host, "port": json.Number(port), "user": "night", "path": "/", "auth": "password", "password": secret,
			"host_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.HostKey))),
		}
		if change != nil {
			change(fields)
		}
		encoded, err := json.Marshal(map[string]any{"id": "vault", "kind": "sftp", "name": "Vault", "read_only": true, "fields": fields})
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

	// A wrong password fails the check "sign in" after one offer.
	status, tested := request(http.MethodPost, "/api/sources/test", body(wrong, nil), "")
	if status != http.StatusOK || tested["ok"] == true || !strings.Contains(answers[len(answers)-1], `"sign in"`) {
		t.Fatalf("the test with a wrong password answered %d: %s", status, answers[len(answers)-1])
	}
	if offers := server.Passwords.Load(); offers != 1 {
		t.Fatalf("the server saw %d passwords for one test, want 1", offers)
	}

	status, tested = request(http.MethodPost, "/api/sources/test", body(password, nil), "")
	testID, _ := tested["test_id"].(string)
	if status != http.StatusOK || tested["ok"] != true || testID == "" {
		t.Fatalf("the test answered %d: %s", status, answers[len(answers)-1])
	}
	_, list := request(http.MethodGet, "/api/sources", "", "")
	if status, _ := request(http.MethodPost, "/api/sources", sourceBodyWithTestID(t, body(password, nil), testID), list["etag"].(string)); status != http.StatusCreated {
		t.Fatalf("create answered %d: %s", status, answers[len(answers)-1])
	}
	_, list = request(http.MethodGet, "/api/sources", "", "")
	item := sourceItem(t, list, "vault")
	saved, _ := item["fields"].(map[string]any)
	if saved["password"] != maskedSecret || saved["auth"] != "password" || saved["read_connections"] != float64(3) || saved["write_connections"] != float64(2) || saved["refresh_interval"] != "1m0s" || item["read_only"] != true {
		t.Fatalf("the saved source: %+v", item)
	}

	// The saved password goes only to the server it was saved for: the mask
	// with another host, port or host key is refused before anything connects.
	other := startSFTPAuthTestServer(t, password)
	_, otherPort, err := net.SplitHostPort(other.Address)
	must(t, err)
	for name, change := range map[string]func(map[string]any){
		"another port": func(fields map[string]any) { fields["port"] = json.Number(otherPort) },
		"another host": func(fields map[string]any) { fields["host"] = "localhost" },
		"another host key": func(fields map[string]any) {
			fields["host_key"] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(other.HostKey)))
		},
	} {
		if status, _ := request(http.MethodPost, "/api/sources/test", body(maskedSecret, change), ""); status != http.StatusConflict || !strings.Contains(answers[len(answers)-1], "credentials_required") {
			t.Fatalf("%s with the saved password answered %d: %s", name, status, answers[len(answers)-1])
		}
	}
	if offers := other.Passwords.Load() + other.Attempts.Load(); offers != 0 {
		t.Fatalf("the other server saw %d sign-in attempts with the saved password", offers)
	}
	// With the mask and the saved server, the saved password is used.
	if status, tested := request(http.MethodPost, "/api/sources/test", body(maskedSecret, nil), ""); status != http.StatusOK || tested["ok"] != true {
		t.Fatalf("the test with the saved password answered %d: %s", status, answers[len(answers)-1])
	}
	request(http.MethodPost, "/api/sources/vault/test", "{}", "")
	request(http.MethodGet, "/api/sources/vault/prompts", "", "")

	stored := string(mustRead(t, e.s.file))
	if !strings.Contains(stored, "kind: sftp") || !strings.Contains(stored, "auth: password") || strings.Contains(stored, wrong) {
		t.Fatalf("the settings file is not as expected")
	}
	for _, answer := range answers {
		if strings.Contains(answer, password) || strings.Contains(answer, wrong) {
			t.Fatal("an answer of the API holds a password")
		}
	}
	if len(got.named("settings.changed")) == 0 {
		t.Fatal("no settings.changed was written, so the search of the records proves nothing")
	}
	records, err := json.Marshal(got.all())
	must(t, err)
	if strings.Contains(string(records), password) || strings.Contains(string(records), wrong) {
		t.Fatal("a log record holds a password")
	}
}

// TestSourcesAPISFTPSavesAWritableSource saves an SFTP source with Read only
// off and the write settings, reads it back, and then turns Read only on: the
// answers folder is refused while it is on. No part of the key is in an answer.
func TestSourcesAPISFTPSavesAWritableSource(t *testing.T) {
	public, private := sftpTestKey(t)
	secrets := sftpTestSecrets(t, private)
	keyFile := sftpTestKeyFile(t, private)
	server := startSFTPTestServer(t, public)
	setup, err := sftpConnect(context.Background(), sftpTestTarget(server, keyFile))
	must(t, err)
	must(t, setup.Mkdir("/prompts"))
	must(t, setup.Close())

	host, port, err := net.SplitHostPort(server.Address)
	must(t, err)
	body := func(readOnly bool, change func(map[string]any)) string {
		fields := map[string]any{
			"host": host, "port": json.Number(port), "user": "night", "path": "/prompts", "key_file": keyFile,
			"host_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.HostKey))),
		}
		fields["outputs"], fields["claim_mode"], fields["write_connections"] = "/answers", "atomic", json.Number("1")
		if change != nil {
			change(fields)
		}
		encoded, err := json.Marshal(map[string]any{"id": "depot", "kind": "sftp", "name": "Depot", "read_only": readOnly, "fields": fields})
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

	// The kind lists the new field with its choices, and write_connections as a number.
	_, list := request(http.MethodGet, "/api/sources", "", "")
	listed, _ := json.Marshal(list["kinds"])
	if !strings.Contains(string(listed), `"claim_mode"`) || !strings.Contains(string(listed), `"atomic"`) {
		t.Fatalf("the kinds of the API: %s", listed)
	}

	// With Read only on, an answers folder is refused and nothing is saved.
	if status, _ := request(http.MethodPost, "/api/sources", body(true, nil), list["etag"].(string)); (status < 400 || status >= 500) || !strings.Contains(answers[len(answers)-1], "outputs must be empty while read_only is true") {
		t.Fatalf("a read-only source with an answers folder answered %d: %s", status, answers[len(answers)-1])
	}
	// An answers folder that holds the prompts folder is refused, too.
	for _, folder := range []string{"/prompts", "/prompts/answers", "/"} {
		change := func(fields map[string]any) { fields["outputs"] = folder }
		if status, _ := request(http.MethodPost, "/api/sources", body(false, change), list["etag"].(string)); (status < 400 || status >= 500) || !strings.Contains(answers[len(answers)-1], "outputs must be separate from") {
			t.Fatalf("the answers folder %s answered %d: %s", folder, status, answers[len(answers)-1])
		}
	}

	status, tested := request(http.MethodPost, "/api/sources/test", body(false, nil), "")
	testID, _ := tested["test_id"].(string)
	if status != http.StatusOK || tested["ok"] != true || testID == "" {
		t.Fatalf("the test answered %d: %s", status, answers[len(answers)-1])
	}
	_, list = request(http.MethodGet, "/api/sources", "", "")
	if status, _ := request(http.MethodPost, "/api/sources", sourceBodyWithTestID(t, body(false, nil), testID), list["etag"].(string)); status != http.StatusCreated {
		t.Fatalf("create answered %d: %s", status, answers[len(answers)-1])
	}
	_, list = request(http.MethodGet, "/api/sources", "", "")
	item := sourceItem(t, list, "depot")
	saved, _ := item["fields"].(map[string]any)
	if item["read_only"] != false || saved["outputs"] != "/answers" || saved["claim_mode"] != "atomic" || saved["write_connections"] != float64(1) || saved["key_file"] != keyFile {
		t.Fatalf("the saved source: %+v", item)
	}
	if _, ok := saved["password"]; ok && saved["password"] != "" {
		t.Fatalf("a key source answers with a password: %+v", saved)
	}

	// The stored file has the settings, and no answer or file holds a key.
	stored := string(mustRead(t, e.s.file))
	for _, want := range []string{"kind: sftp", "read_only: false", "outputs: /answers", "claim_mode: atomic", "write_connections: 1"} {
		if !strings.Contains(stored, want) {
			t.Fatalf("the settings file has no %q:\n%s", want, stored)
		}
	}
	sftpTestNoKey(t, "the settings file", stored, secrets)
	for _, answer := range answers {
		sftpTestNoKey(t, "an answer of the API", answer, secrets)
	}
}
