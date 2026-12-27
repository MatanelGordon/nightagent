package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// bridgeTest is a bridge with a client at its other end.
type bridgeTest struct {
	t      *testing.T
	in     *io.PipeWriter
	got    chan map[string]any
	ended  chan error
	log    *lockedText
	bridge *mcpBridge
}

type lockedText struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *lockedText) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *lockedText) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

func openBridge(t *testing.T, address, token string, change func(*mcpBridge)) *bridgeTest {
	t.Helper()
	file := filepath.Join(t.TempDir(), "token")
	must(t, os.WriteFile(file, []byte(token+"\n"), 0600))
	target, err := bridgeURL(address)
	must(t, err)
	in, input := io.Pipe()
	output, out := io.Pipe()
	b := &bridgeTest{t: t, in: input, got: make(chan map[string]any, 64), ended: make(chan error, 1), log: &lockedText{}}
	b.bridge = newMCPBridge(target.String(), file, out, b.log)
	if change != nil {
		change(b.bridge)
	}
	go func() {
		b.ended <- b.bridge.serve(t.Context(), in)
		_ = out.Close()
	}()
	go func() {
		defer close(b.got)
		lines := bufio.NewScanner(output)
		lines.Buffer(nil, maxMCPBytes)
		for lines.Scan() {
			var message map[string]any
			if err := json.Unmarshal(lines.Bytes(), &message); err != nil {
				t.Errorf("a line that is no message: %s", lines.Text())
				return
			}
			b.got <- message
		}
	}()
	t.Cleanup(func() { _ = input.Close() })
	return b
}

func (b *bridgeTest) send(line string) {
	b.t.Helper()
	if _, err := io.WriteString(b.in, line+"\n"); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bridgeTest) next() map[string]any {
	b.t.Helper()
	return nextMCP(b.t, b.got)
}

func mcpTestServer(t *testing.T, e *engine) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(e.handler())
	t.Cleanup(server.Close)
	return server
}

func TestBridgeCarriesBothGenerations(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	b := openBridge(t, mcpTestServer(t, e).URL, read, nil)
	b.send(modernBody("server/discover", map[string]any{}))
	if got := b.next(); !strings.Contains(fmt.Sprint(got["result"]), mcpModernVersion) || got["error"] != nil {
		t.Errorf("discover: %v", got)
	}
	b.send(modernBody("tools/call", map[string]any{"name": "night_look", "arguments": map[string]any{"what": "status"}}))
	if got := b.next(); got["error"] != nil || !strings.Contains(fmt.Sprint(got["result"]), "healthy") {
		t.Errorf("a modern call: %v", got)
	}
	b.send(modernBody("resources/read", map[string]any{"uri": resourceStatus}))
	if got := b.next(); got["error"] != nil {
		t.Errorf("a resource: %v", got)
	}
	b.send(oldBody("initialize", `"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}`))
	got := b.next()
	if result, _ := got["result"].(map[string]any); result["protocolVersion"] != "2025-06-18" || strings.Contains(fmt.Sprint(result), "claude/channel") {
		t.Errorf("initialize: %v", got)
	}
	b.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	b.send(oldBody("tools/list", ""))
	if got = b.next(); !strings.Contains(fmt.Sprint(got["result"]), "night_wait") || strings.Contains(fmt.Sprint(got["result"]), "night_plan") {
		t.Errorf("tools/list: %v", got)
	}
	b.send("no message")
	if got = b.next(); !strings.Contains(fmt.Sprint(got["error"]), "-32700") {
		t.Errorf("a line without a message: %v", got)
	}
	must(t, b.in.Close())
	select {
	case err := <-b.ended:
		must(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the bridge outlives its input")
	}
}

// A long wait shows progress, runs beside other calls and ends when canceled.
func TestBridgeWaitsAndCancels(t *testing.T) {
	quickHeartbeat(t)
	e, read, _ := mcpTestEngine(t, nil)
	r := openRun(t, e, "r1")
	b := openBridge(t, mcpTestServer(t, e).URL, read, nil)
	wait := func(id, step string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"tools/call","params":{"name":"night_wait","arguments":{"run":"r1","step":%q,"seconds":600},"_meta":{"progressToken":%q}}}`, id, step, id)
	}
	b.send(wait("first", "1a-plan"))
	if got := b.next(); got["method"] != "notifications/progress" {
		t.Fatalf("no progress: %v", got)
	}
	b.send(wait("second", "1b-build"))
	b.send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"first"}}`)
	for open := true; open; time.Sleep(time.Millisecond) {
		b.bridge.mu.Lock()
		_, open = b.bridge.open[`"first"`]
		b.bridge.mu.Unlock()
	}
	endStep(e, r, "1a-plan.md", "done", "step.done")
	endStep(e, r, "1b-build.md", "done", "step.done")
	for {
		got := b.next()
		if got["method"] != nil {
			continue
		}
		if got["id"] != "second" || !strings.Contains(fmt.Sprint(got["result"]), "1b-build.md") {
			t.Errorf("answer: %v", got)
		}
		return
	}
}

func TestBridgeSaysWhatIsWrong(t *testing.T) {
	e, read, _ := mcpTestEngine(t, nil)
	off, offRead, _ := mcpTestEngine(t, nil)
	swapSettings(t, off, func(c config) { c["mcp"]["enabled"] = false })
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/moved/mcp":
			http.Redirect(w, r, "/other", http.StatusFound)
		case "/cut/mcp":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, ": still here\n\n")
		case "/silent/mcp":
			_, _ = io.Copy(io.Discard, r.Body) // Only then does the server see that the client left.
			<-r.Context().Done()
		default:
			t.Errorf("the token went to %s", r.URL.Path)
		}
	}))
	t.Cleanup(page.Close)
	// Not the port of a server that was closed: the next server can be given that one.
	const nobody = "http://127.0.0.1:1"
	for _, test := range []struct{ name, url, token, want string }{
		{"a wrong token", mcpTestServer(t, e).URL, "nightagent_r_wrong", "answered 401: Send the access token"},
		{"switched off", mcpTestServer(t, off).URL, offRead, "answered 404: MCP is switched off"},
		{"nobody there", nobody, read, "cannot be reached at " + nobody + "/mcp"},
		{"a redirect", page.URL + "/moved", read, "answered 302"},
		{"cut off", page.URL + "/cut", read, "ended before its answer"},
		{"silent", page.URL + "/silent", read, "no sign of life"},
	} {
		t.Run(test.name, func(t *testing.T) {
			b := openBridge(t, test.url, test.token, func(b *mcpBridge) { b.quiet = 300 * time.Millisecond })
			b.send(`{"jsonrpc":"2.0","id":7,"method":"tools/list"}`)
			got := b.next()
			if text := fmt.Sprint(got["error"]); got["id"] != 7.0 || !strings.Contains(text, test.want) || strings.Contains(text, test.token) {
				t.Errorf("%v, want %q", got, test.want)
			}
		})
	}
}

func TestBridgeArguments(t *testing.T) {
	file := filepath.Join(t.TempDir(), "token")
	must(t, os.WriteFile(file, []byte("nightagent_r_x"), 0600))
	empty := filepath.Join(t.TempDir(), "empty")
	must(t, os.WriteFile(empty, nil, 0600))
	for _, test := range []struct {
		args []string
		want string // of the error or, without one, of the log
	}{
		{nil, "needs --url and --token-file"},
		{[]string{"--url", "https://night.example.com"}, "needs --url and --token-file"},
		{[]string{"--url", "night.example.com", "--token-file", file}, "http or https"},
		{[]string{"--url", "https://me:secret@night.example.com", "--token-file", file}, "no user name"},
		{[]string{"--url", "https://night.example.com", "--token-file", file + "-none"}, "cannot be read"},
		{[]string{"--url", "https://night.example.com", "--token-file", empty}, "must hold the token"},
		{[]string{"--url", "https://night.example.com", "--token-file", file, "--channel", "--events", "step"}, `no "step"`},
		{[]string{"--url", "http://night.example.com", "--token-file", file}, "plain http"},
		{[]string{"--url", "http://127.0.0.1:1/", "--token-file", file}, ""},
	} {
		var log lockedText
		err := runMCPBridge(context.Background(), test.args, strings.NewReader(""), io.Discard, &log)
		text := log.String()
		if err != nil {
			text = err.Error()
		}
		if !strings.Contains(text, test.want) || test.want == "" && text != "" {
			t.Errorf("%v: %q, want %q", test.args, text, test.want)
		}
	}
	for given, want := range map[string]string{
		"https://night.example.com": "https://night.example.com/mcp", "https://night.example.com/": "https://night.example.com/mcp",
		"http://10.0.0.1:8080/night/": "http://10.0.0.1:8080/night/mcp", " https://night.example.com/mcp ": "https://night.example.com/mcp",
	} {
		got, err := bridgeURL(given)
		if must(t, err); got.String() != want {
			t.Errorf("%s became %s", given, got)
		}
	}
}

func TestChannelPushesEvents(t *testing.T) {
	quickHeartbeat(t)
	e, read, _ := mcpTestEngine(t, nil)
	r := openRun(t, e, "pushed") // An ID of its own: the feed tells the end of a step once.
	handler, waits := e.handler(), make(chan struct{}, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if strings.Contains(string(body), fmt.Sprintf(`"seconds":%d`, waitMostSeconds)) {
			waits <- struct{}{}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	b := openBridge(t, server.URL, read, func(b *mcpBridge) { b.channel = []string{"step_finished", "run_finished"} })
	b.send(modernBody("server/discover", map[string]any{}))
	if got := b.next(); !strings.Contains(fmt.Sprint(got["error"]), "-32601") {
		t.Fatalf("a channel took the new handshake: %v", got)
	}
	b.send(oldBody("initialize", `"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}`))
	if got := fmt.Sprint(b.next()["result"]); !strings.Contains(got, "claude/channel:map[]") || !strings.Contains(got, "tools:map[]") || !strings.Contains(got, "arrive as <channel") {
		t.Fatalf("initialize: %s", got)
	}
	b.send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	select {
	case <-waits: // It has a cursor, so nothing from here on is lost.
	case <-time.After(10 * time.Second):
		t.Fatal("the channel does not wait")
	}
	endStep(e, r, "1a-plan.md", "failed", "step.failed")
	got := b.next()
	params, _ := got["params"].(map[string]any)
	if meta := fmt.Sprint(params["meta"]); got["method"] != "notifications/claude/channel" || meta != "map[event:step_finished run:pushed status:failed step:1a-plan.md]" {
		t.Errorf("event: %v", got)
	}
	if text := fmt.Sprint(params["content"]); text != "Step 1a-plan.md of run pushed ended: failed. Look with night_look what=step, run=pushed, step=1a-plan.md." {
		t.Errorf("content: %s", text)
	}
	endStep(e, r, "1b-build.md", "skipped", "step.skipped")
	events.feed.take(feedRecord("run.finished", "pushed", "", fields{"failed": 1, "skipped": 1}))
	b.next()
	if text := fmt.Sprint(b.next()["params"]); !strings.Contains(text, "Run pushed finished: 1 failed, 1 skipped. Look with night_look what=run, run=pushed.") {
		t.Errorf("run: %s", text)
	}
}
