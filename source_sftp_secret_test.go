package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// sftpTestNeedsPassword skips a test of the password sign in while the kind
// has no field for it.
func sftpTestNeedsPassword(t *testing.T) {
	t.Helper()
	for _, field := range sftpSourceFields {
		if field.Key == "password" {
			return
		}
	}
	t.Skip("the kind sftp has no field password: the password sign in is not in this tree")
}

// sftpTestPassword makes a password for one test. No other text looks like it,
// so finding it anywhere is a leak.
func sftpTestPassword(t *testing.T) string {
	t.Helper()
	random := make([]byte, 12)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	return "S1-test-pass-" + hex.EncodeToString(random)
}

// sftpTestPasswordSource opens the source of a folder on the test server that
// signs in with a password.
func sftpTestPasswordSource(t *testing.T, server *sftpTestServer, password, folder string, timeout time.Duration) *sftpSource {
	t.Helper()
	host, port, err := net.SplitHostPort(server.Address)
	must(t, err)
	number, err := strconv.Atoi(port)
	must(t, err)
	config := sourceConfig{ID: "drop", Kind: "sftp", Name: "Drop", Enabled: true, ReadOnly: true, Snapshot: "keep", Timeout: timeout, Fields: map[string]any{
		"host": host, "port": number, "user": "night", "path": folder, "auth": "password", "password": password, "key_file": "", "key_env": "", "outputs": "",
		"host_key": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.HostKey))),
	}}
	opened, err := openSFTPSource(config, sourceEnv{})
	must(t, err)
	return opened.(*sftpSource)
}

// sftpSwept is every text the app gave out for a source during a test.
type sftpSwept struct {
	t     *testing.T
	texts map[string][]string
}

func (s *sftpSwept) add(what string, value any) {
	s.t.Helper()
	text, isText := value.(string)
	if err, isError := value.(error); isError && err != nil {
		text, isText = fmt.Sprintf("%v\n%+v\n%#v", err, err, err), true
	}
	if !isText {
		encoded, err := json.Marshal(value)
		must(s.t, err)
		text = string(encoded) + fmt.Sprintf("\n%v\n%+v\n%#v", value, value, value)
	}
	s.texts[what] = append(s.texts[what], text)
}

// use asks the source for everything it answers, and keeps what it said.
func (s *sftpSwept) use(what string, src source) {
	s.t.Helper()
	entries, err := src.List(context.Background())
	s.add(what+": List", err)
	s.add(what+": the entries", entries)
	_, _, err = src.Read(context.Background(), sourceEntry{Name: "a.md"})
	s.add(what+": Read", err)
	s.add(what+": Check", src.Check(context.Background()))
	if pooled, ok := src.(interface{ PoolState() sftpPoolState }); ok {
		s.add(what+": the pool", pooled.PoolState())
	}
}

// TestSFTPSecretSweep takes an SFTP source with each way to sign in through a
// refused sign in, a server that opens no session, a changed host key and a
// server that hangs. Nothing the app gives out (the answers of the API with
// the state of the pool, errors, health checks, log records) holds the
// password or a piece of the private key. The settings file holds no piece of
// a key and no password that was only tried; it holds the saved password, as
// it holds the secret of an S3 source.
func TestSFTPSecretSweep(t *testing.T) {
	t.Run("key", func(t *testing.T) { sftpSecretSweep(t, false) })
	t.Run("password", func(t *testing.T) {
		sftpTestNeedsPassword(t)
		sftpSecretSweep(t, true)
	})
}

func sftpSecretSweep(t *testing.T, withPassword bool) {
	got := captureEvents(t)
	public, private := sftpTestKey(t)
	_, otherPrivate := sftpTestKey(t)
	secrets := append(sftpTestSecrets(t, private), sftpTestSecrets(t, otherPrivate)...)
	keyFile, otherKeyFile := sftpTestKeyFile(t, private), sftpTestKeyFile(t, otherPrivate)
	password, wrong := sftpTestPassword(t), sftpTestPassword(t)
	server := startSFTPTestServer(t, public)
	server.SetPassword(password)
	swept := &sftpSwept{t: t, texts: map[string][]string{}}

	host, port, err := net.SplitHostPort(server.Address)
	must(t, err)
	hostKey := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.HostKey)))
	body := func(refused bool) string {
		fields := map[string]any{"host": host, "port": json.Number(port), "user": "night", "path": "/", "host_key": hostKey}
		switch {
		case withPassword && refused:
			fields["auth"], fields["password"] = "password", wrong
		case withPassword:
			fields["auth"], fields["password"] = "password", password
		case refused:
			fields["key_file"] = otherKeyFile
		default:
			fields["key_file"] = keyFile
		}
		encoded, err := json.Marshal(map[string]any{"id": "depot", "kind": "sftp", "name": "Depot", "read_only": true, "timeout": "5s", "fields": fields})
		must(t, err)
		return string(encoded)
	}
	e := sourcesAPIEngine(t, "")
	request := func(what, method, path, payload, tag string) (int, map[string]any) {
		t.Helper()
		status, _, decoded, raw := sourceRequest(t, e, method, path, payload, tag)
		swept.add("the API: "+what, raw)
		return status, decoded
	}
	fetchHostKey := func(what string) {
		t.Helper()
		status, answer := request(what+": host key", http.MethodPost, "/api/sources/host-key", fmt.Sprintf(`{"host":%q,"port":%s}`, host, port), "")
		if status == http.StatusOK && answer["host_key"] == "" {
			t.Fatalf("%s: the fetch of the host key answered without a key", what)
		}
	}

	// The source is tested and saved while the server is well.
	status, tested := request("test", http.MethodPost, "/api/sources/test", body(false), "")
	testID, _ := tested["test_id"].(string)
	if status != http.StatusOK || tested["ok"] != true || testID == "" {
		t.Fatalf("the test of the source answered %d: %v", status, tested)
	}
	_, list := request("list", http.MethodGet, "/api/sources", "", "")
	if status, answer := request("create", http.MethodPost, "/api/sources", sourceBodyWithTestID(t, body(false), testID), list["etag"].(string)); status != http.StatusCreated {
		t.Fatalf("create answered %d: %v", status, answer)
	}
	src, ok := e.sourceNamed("depot")
	if !ok {
		t.Fatal("the saved source is not open")
	}
	fetchHostKey("well")
	round := func(what string) {
		t.Helper()
		swept.use(what, src)
		request(what+": list", http.MethodGet, "/api/sources", "", "")
		request(what+": prompts", http.MethodGet, "/api/sources/depot/prompts", "", "")
		request(what+": saved test", http.MethodPost, "/api/sources/depot/test", "{}", "")
		request(what+": draft test", http.MethodPost, "/api/sources/test", body(false), "")
	}
	round("well")
	if entries, err := src.List(context.Background()); err != nil {
		t.Fatalf("the saved source does not list while the server is well: %v (%d entries)", err, len(entries))
	}

	// A sign in that the server refuses: a draft with a wrong password or
	// another key, and the saved source after the server changed its password.
	attempts := server.SignIns.Load() + server.Passwords.Load()
	if status, answer := request("refused draft", http.MethodPost, "/api/sources/test", body(true), ""); status == http.StatusOK && answer["ok"] == true {
		t.Fatal("the test of a draft that cannot sign in passed")
	}
	if server.SignIns.Load()+server.Passwords.Load() == attempts {
		t.Fatal("the refused draft never reached the server, so it proves nothing")
	}
	if withPassword {
		server.SetPassword(sftpTestPassword(t))
		server.Drop()
		round("refused sign in")
		server.SetPassword(password)
	}

	// A server that signs in and opens no session.
	server.RefuseSessionFrom.Store(1)
	server.Drop()
	round("no session")
	server.RefuseSessionFrom.Store(0)

	// A server that shows another host key from now on.
	server.NewHostKeyAfter.Store(1)
	server.Drop()
	round("another host key")
	fetchHostKey("another host key")
	server.NewHostKeyAfter.Store(0)

	// A server that signs in and then answers nothing, with a source of a
	// short time limit: the saved one may wait five seconds for each answer.
	server.Hang.Store(true)
	server.Drop()
	var hanging *sftpSource
	if withPassword {
		hanging = sftpTestPasswordSource(t, server, password, "/", time.Second)
	} else {
		hanging = sftpTestSource(t, server, keyFile, "/", time.Second)
	}
	swept.use("hang", hanging)
	swept.add("hang: the target", fmt.Sprintf("%v %+v %#v", hanging.target, hanging.target, hanging.config.Fields["key_file"]))
	sftpTestLeft(t, server, hanging)

	records := got.all()
	if len(records) == 0 {
		t.Fatal("no log record was written, so the search of the records proves nothing")
	}
	swept.add("the log records", records)
	if len(swept.texts) < 30 {
		t.Fatalf("only %d texts were kept, so the search proves little", len(swept.texts))
	}
	for what, texts := range swept.texts {
		for _, text := range texts {
			sftpTestNoKey(t, what, text, secrets)
			if strings.Contains(text, password) || strings.Contains(text, wrong) {
				t.Fatalf("%s holds a password", what)
			}
		}
	}
	stored := string(mustRead(t, e.s.file))
	if !strings.Contains(stored, "kind: sftp") {
		t.Fatalf("the settings file holds no SFTP source:\n%d bytes", len(stored))
	}
	sftpTestNoKey(t, "the settings file", stored, secrets)
	if strings.Contains(stored, wrong) {
		t.Fatal("the settings file holds a password that was only tried")
	}
}

// TestSFTPPasswordSignInAtAHostileServer: a source that signs in with a
// password offers it once for each connection, offers no key, and says
// nothing of the password when the server refuses it.
func TestSFTPPasswordSignInAtAHostileServer(t *testing.T) {
	sftpTestNeedsPassword(t)
	password := sftpTestPassword(t)
	server := startSFTPTestServer(t, nil)
	server.SetPassword(password)

	src := sftpTestPasswordSource(t, server, password, "/", 5*time.Second)
	if _, err := src.List(context.Background()); err != nil {
		t.Fatalf("the listing with the right password: %v", err)
	}
	sftpTestLeft(t, server, src)
	if offers, connects := server.Passwords.Load(), server.Connects.Load(); offers != connects || server.SignIns.Load() != 0 {
		t.Fatalf("%d passwords and %d keys were offered on %d connections", offers, server.SignIns.Load(), connects)
	}

	// One direct check with a wrong password is one offer.
	offers := server.Passwords.Load()
	wrong := sftpTestPassword(t)
	src = sftpTestPasswordSource(t, server, wrong, "/", 5*time.Second)
	health := src.Check(context.Background())
	if got := sftpTestChecks(health); got != "connect ok, host key ok, sign in failed" || health.OK {
		t.Fatalf("checks with a wrong password = %q, ok = %v", got, health.OK)
	}
	if tried := server.Passwords.Load() - offers; tried != 1 {
		t.Fatalf("the server saw %d passwords for one check, want 1", tried)
	}
	err := sftpTestHeld(t, server, src, "List with a wrong password", func() error {
		_, err := src.List(context.Background())
		return err
	})
	for _, text := range []string{err.Error(), fmt.Sprintf("%+v %#v", err, err), fmt.Sprintf("%+v %v", health, src.target)} {
		if strings.Contains(text, wrong) || strings.Contains(text, password) {
			t.Fatal("a text of the refused sign in holds a password")
		}
	}
	if server.SignIns.Load() != 0 {
		t.Fatal("a key was offered by a source that signs in with a password")
	}
}
