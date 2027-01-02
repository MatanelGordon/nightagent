package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// sftpAuthTestFetchTime shortens the time limit of a host key fetch for one test.
func sftpAuthTestFetchTime(t *testing.T, limit time.Duration) {
	t.Helper()
	previous := sftpHostKeyFetchTime
	sftpHostKeyFetchTime = limit
	t.Cleanup(func() { sftpHostKeyFetchTime = previous })
}

func sftpAuthTestHostKeyBody(t *testing.T, address string) string {
	t.Helper()
	host, port, err := net.SplitHostPort(address)
	must(t, err)
	return fmt.Sprintf(`{"host":%q,"port":%s}`, host, port)
}

// TestSourcesHostKeyFetch: the fetch answers with the key the server shows,
// signs in nowhere, saves nothing and writes the key into no log record.
func TestSourcesHostKeyFetch(t *testing.T) {
	got := captureEvents(t)
	server := startSFTPAuthTestServer(t, sftpAuthTestPassword(t))
	e := sourcesAPIEngine(t, "")
	before := string(mustRead(t, e.s.file))
	_, _, list, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")

	status, _, answer, raw := sourceRequest(t, e, http.MethodPost, "/api/sources/host-key", sftpAuthTestHostKeyBody(t, server.Address), "")
	if status != http.StatusOK {
		t.Fatalf("the fetch answered %d: %s", status, raw)
	}
	host, port, err := net.SplitHostPort(server.Address)
	must(t, err)
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.HostKey)))
	fingerprint := ssh.FingerprintSHA256(server.HostKey)
	if answer["host"] != host || fmt.Sprint(answer["port"]) != port || answer["type"] != "ssh-ed25519" || answer["fingerprint"] != fingerprint || answer["host_key"] != line || len(answer) != 5 {
		t.Fatalf("the fetch answered %s", raw)
	}
	if !strings.HasPrefix(fingerprint, "SHA256:") {
		t.Fatalf("fingerprint = %q", fingerprint)
	}
	// The answer is a key that the settings accept as host_key.
	if _, err := sftpHostKey("vault", line); err != nil {
		t.Fatal(err)
	}

	sftpAuthTestQuiet(t, server)
	// Not even the request "none", with which a client asks what it may use
	// and which carries the account name, reached the server.
	if requests, offers := server.Requests.Load(), server.Passwords.Load(); requests != 0 || offers != 0 {
		t.Fatalf("the server saw %d sign-in requests and %d passwords, want none", requests, offers)
	}
	if after := string(mustRead(t, e.s.file)); after != before {
		t.Fatal("the fetch changed the settings file")
	}
	_, _, listAfter, _ := sourceRequest(t, e, http.MethodGet, "/api/sources", "", "")
	if listAfter["etag"] != list["etag"] || len(listAfter["items"].([]any)) != len(list["items"].([]any)) {
		t.Fatal("the fetch changed the sources")
	}
	records, err := json.Marshal(got.all())
	must(t, err)
	if strings.Contains(string(records), fingerprint) || strings.Contains(string(records), strings.Fields(line)[1]) {
		t.Fatal("a log record holds the fetched key")
	}
	if sftpHostKeyFetching.Load() {
		t.Fatal("the fetch is still marked as running")
	}

	// The port is 22 when none is given: the request is accepted as one.
	sftpAuthTestFetchTime(t, 300*time.Millisecond)
	if status, _, _, raw := sourceRequest(t, e, http.MethodPost, "/api/sources/host-key", `{"host":"127.0.0.1"}`, ""); status == http.StatusBadRequest {
		t.Fatalf("a request without a port answered 400: %s", raw)
	}
}

// TestSourcesHostKeyRefusesBadInput: host and port follow the rules of the
// source, and the answer never repeats what was sent.
func TestSourcesHostKeyRefusesBadInput(t *testing.T) {
	e := sourcesAPIEngine(t, "")
	for name, body := range map[string]string{
		"no host":            `{"port":22}`,
		"empty host":         `{"host":"","port":22}`,
		"host with a path":   `{"host":"example.com/x","port":22}`,
		"host with a user":   `{"host":"night@example.com","port":22}`,
		"host with a space":  `{"host":"example.com evil","port":22}`,
		"host of two lines":  `{"host":"example.com\nevil","port":22}`,
		"host that is long":  `{"host":"` + strings.Repeat("a", 254) + `","port":22}`,
		"port zero":          `{"host":"sftp.example.com","port":0}`,
		"port too high":      `{"host":"sftp.example.com","port":65536}`,
		"port as text":       `{"host":"sftp.example.com","port":"22"}`,
		"an unknown field":   `{"host":"sftp.example.com","port":22,"user":"night"}`,
		"a password":         `{"host":"sftp.example.com","port":22,"password":"not-used-here"}`,
		"no JSON":            `host=sftp.example.com`,
		"a negative port":    `{"host":"sftp.example.com","port":-1}`,
		"a port with a part": `{"host":"sftp.example.com","port":22.5}`,
	} {
		status, _, _, raw := sourceRequest(t, e, http.MethodPost, "/api/sources/host-key", body, "")
		if status != http.StatusBadRequest || !strings.Contains(raw, `"invalid_request"`) {
			t.Errorf("%s: answered %d %s, want 400", name, status, raw)
		}
		if strings.Contains(raw, "evil") || strings.Contains(raw, "aaaa") || strings.Contains(raw, "not-used-here") {
			t.Errorf("%s: the answer repeats the request: %s", name, raw)
		}
	}
	if sftpHostKeyFetching.Load() {
		t.Fatal("a refused request is marked as a running fetch")
	}
}

// TestSourcesHostKeyIsGuarded: the route has the guard of every changing
// request, as POST /api/sources/test has, and only POST reaches it.
func TestSourcesHostKeyIsGuarded(t *testing.T) {
	server := startSFTPAuthTestServer(t, sftpAuthTestPassword(t))
	body := sftpAuthTestHostKeyBody(t, server.Address)
	e := sourcesAPIEngine(t, "")
	for _, route := range []string{"/api/sources/host-key", "/api/sources/test"} {
		for name, c := range map[string]struct {
			change func(*http.Request)
			want   int
		}{
			"a request of another site": {func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, http.StatusForbidden},
			"a form":                    {func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") }, http.StatusUnsupportedMediaType},
			"plain text":                {func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, http.StatusUnsupportedMediaType},
		} {
			if response := send(e, http.MethodPost, route, body, c.change); response.Code != c.want {
				t.Errorf("%s, %s: answered %d, want %d", route, name, response.Code, c.want)
			}
		}
	}
	if response := send(e, http.MethodGet, "/api/sources/host-key", "", nil); response.Code != http.StatusNotFound {
		t.Errorf("GET answered %d, want 404", response.Code)
	}

	// With a login set, the fetch needs it like every other request.
	locked := sourcesAPIEngine(t, "server:\n  username: night\n  password: "+sftpAuthTestPassword(t)+"\n")
	for _, route := range []string{"/api/sources/host-key", "/api/sources/test"} {
		if response := send(locked, http.MethodPost, route, body, nil); response.Code != http.StatusUnauthorized {
			t.Errorf("%s without the login answered %d, want 401", route, response.Code)
		}
	}
	sftpAuthTestQuiet(t, server)
	if requests := server.Requests.Load(); requests != 0 {
		t.Fatalf("the server saw %d sign-in requests", requests)
	}
}

// TestSourcesHostKeyUnreachable: a closed port and a port that is no SSH
// server answer 502 with a fixed sentence, and nothing the other side sent.
func TestSourcesHostKeyUnreachable(t *testing.T) {
	e := sourcesAPIEngine(t, "")
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	closedAddress := closed.Addr().String()
	must(t, closed.Close())

	web, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := web.Accept()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("HTTP/1.1 400 Bad Request\r\nX-Inner: inner-service-banner\r\n\r\n"))
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() {
		_ = web.Close()
		<-done
	})

	for name, c := range map[string][2]string{
		"a closed port": {closedAddress, "the server cannot be reached"},
		"no SSH server": {web.Addr().String(), "the server did not answer as an SSH server"},
	} {
		status, _, answer, raw := sourceRequest(t, e, http.MethodPost, "/api/sources/host-key", sftpAuthTestHostKeyBody(t, c[0]), "")
		if status != http.StatusBadGateway || answer["error"] != c[1] || answer["code"] != "host_key_unavailable" {
			t.Errorf("%s: answered %d %s, want 502 %q", name, status, raw, c[1])
		}
		if strings.Contains(raw, "inner-service-banner") || strings.Contains(raw, "HTTP/1.1") || strings.Contains(raw, "refused") || strings.Contains(raw, "dial") || len(raw) > sftpDetailLimit+200 {
			t.Errorf("%s: the answer repeats what the network said: %s", name, raw)
		}
	}
}

// TestSourcesHostKeyDeadline: a server that never answers ends the fetch at
// its time limit with 504, and a second fetch meanwhile is refused with 429.
func TestSourcesHostKeyDeadline(t *testing.T) {
	sftpAuthTestFetchTime(t, 600*time.Millisecond)
	e := sourcesAPIEngine(t, "")
	body := sftpAuthTestHostKeyBody(t, startSilentServer(t))
	type result struct {
		status int
		raw    string
		took   time.Duration
	}
	first := make(chan result, 1)
	go func() {
		started := time.Now()
		response := send(e, http.MethodPost, "/api/sources/host-key", body, nil)
		first <- result{response.Code, response.Body.String(), time.Since(started)}
	}()
	for end := time.Now().Add(5 * time.Second); !sftpHostKeyFetching.Load(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the first fetch did not start")
		}
	}
	second := send(e, http.MethodPost, "/api/sources/host-key", body, nil)
	if second.Code != http.StatusTooManyRequests || second.Header().Get("Retry-After") == "" || !strings.Contains(second.Body.String(), "host_key_busy") {
		t.Fatalf("a second fetch answered %d %s, want 429", second.Code, second.Body.String())
	}
	got := <-first
	if got.status != http.StatusGatewayTimeout || !strings.Contains(got.raw, "host_key_timeout") || !strings.Contains(got.raw, "the server did not answer in time") {
		t.Fatalf("the fetch from a silent server answered %d %s, want 504", got.status, got.raw)
	}
	if got.took < 500*time.Millisecond || got.took > 3*time.Second {
		t.Fatalf("the fetch took %s with a limit of 600ms", got.took)
	}
	if sftpHostKeyFetching.Load() {
		t.Fatal("the fetch is still marked as running")
	}
	// The next fetch is served again.
	if third := send(e, http.MethodPost, "/api/sources/host-key", body, nil); third.Code != http.StatusGatewayTimeout {
		t.Fatalf("the next fetch answered %d, want 504", third.Code)
	}
}
