package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestChunkingAndReportSchema(t *testing.T) {
	source := "Blue sky.\n\nAn evening over ירושלים.\n\nAnother section with enough words."
	chunks, err := chunk(source, 24, func(value string) int { return len(value) })
	must(t, err)
	if strings.Join(chunks, "") != source || len(chunks) < 2 {
		t.Fatal("chunking lost text")
	}
	for _, part := range chunks {
		if len(part) > 24 {
			t.Fatalf("chunk is too large: %q", part)
		}
	}
	if _, err = parseSummary(testSummary); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`{}`, `null`, `{"title":null}`, testSummary + ` {}`, strings.Replace(testSummary, `"why":"Verified behavior"`, `"why":3`, 1)} {
		if _, err = parseSummary(bad); err == nil {
			t.Fatalf("invalid JSON accepted: %s", bad)
		}
	}
	s := testSettings(t, nil)
	model := fakeModel(s, true)
	result, err := model.summarize(context.Background(), strings.Repeat("A report example with enough characters to split.\n\n", 300))
	must(t, err)
	if model.calls < 4 || result.Title != "Step summary" || result.TLDR == "" {
		t.Fatalf("fallback or long-input mapping failed: %+v (%d calls)", result, model.calls)
	}
}

func TestReportReductionFallbackText(t *testing.T) {
	s := testSettings(t, nil)
	model := newReportModel(s)
	model.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		var payload struct {
			Prompt   string
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			return nil, err
		}
		response := httptest.NewRecorder()
		switch req.URL.Path {
		case "/tokenize":
			respond(response, map[string]int{"count": (len(payload.Prompt) + 2) / 3})
		case "/v1/chat/completions":
			respond(response, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": payload.Messages[0].Content}}}})
		default:
			return nil, fmt.Errorf("unexpected model endpoint %s", req.URL.Path)
		}
		return response.Result(), nil
	})

	result, err := model.summarize(context.Background(), strings.Repeat("The source remains complete after reduction. ", 500))
	must(t, err)
	if result.Notes != "Report generation could not shorten the complete source. See raw output for full details." {
		t.Fatalf("non-converging report note = %q", result.Notes)
	}
}

func TestReportInputAndPullRequests(t *testing.T) {
	source := "Health endpoint verified.\n\n```diff\n+ internal patch\n```\n\nStaging approval pending."
	clean := reportText(source)
	if strings.Contains(clean, "internal patch") || !strings.Contains(clean, "Staging approval pending") {
		t.Fatalf("report filter changed the wrong content: %q", clean)
	}
	pr := "https://github.com/example/nightagent/pull/42"
	got := pullRequests(strings.Join([]string{pr, pr, "https://github.com.example/example/nightagent/pull/88", "https://github.com/example/nightagent/issues/99"}, "\n"))
	if len(got) != 1 || got[0] != pr {
		t.Fatalf("unexpected pull request links: %v", got)
	}
	s := testSettings(t, nil)
	model := fakeModel(s, false)
	result, err := model.summarize(context.Background(), clean)
	must(t, err)
	if model.calls != 1 || result.Title != "Worked through the night" {
		t.Fatalf("short report should go directly to final JSON: %d calls, %+v", model.calls, result)
	}
}

// TestModelError keeps the status and the words of the model server in the
// error, for reports, the connection test and the chat alike.
func TestModelError(t *testing.T) {
	long := strings.Repeat("too long ", 100)
	prefix := "model endpoint /v1/chat/completions returned HTTP 400"
	for _, c := range []struct{ name, kind, body, want string }{
		{"message", "application/json", `{"object":"error","message":"KV cache full","type":"BadRequestError","code":400}`, prefix + ": KV cache full"},
		{"error", "application/json", `{"error":{"message":"Invalid API key","code":400}}`, prefix + ": Invalid API key"},
		{"detail", "application/json", `{"detail":"Not Found"}`, prefix + ": Not Found"},
		{"html", "text/html", "<html><head><title>400 Bad Request</title></head>\n<body><h1>400 Bad Request</h1><hr>nginx &amp; more</body></html>", prefix + ": 400 Bad Request 400 Bad Request nginx & more"},
		{"nothing", "", "", prefix},
		{"long", "application/json", `{"message":"` + long + `"}`, prefix + ": too long too long"},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c.kind != "" {
				w.Header().Set("Content-Type", c.kind)
			}
			w.WriteHeader(400)
			io.WriteString(w, c.body)
		}))
		s := testSettings(t, func(settings config) { settings["report"]["url"] = server.URL })
		_, err := newReportModel(s).send(context.Background(), modelCall{purpose: "test", input: map[string]any{"model": "test-model"}})
		_, tested := testModel(context.Background(), s)
		server.Close()
		var failure *modelError
		if !errors.As(err, &failure) || failure.Status != 400 {
			t.Fatalf("%s: %v", c.name, err)
		}
		if text := err.Error(); !strings.HasPrefix(text, c.want) || c.name != "long" && text != c.want || utf8.RuneCountInString(text) > 300 {
			t.Errorf("%s: %q", c.name, text)
		}
		if tested == nil || tested.Error() != err.Error() {
			t.Errorf("%s: the connection test said %v", c.name, tested)
		}
	}
}

// TestModelErrorHidden: the Test button shows the model server's message with
// known secrets hidden, and the record keeps it hidden too (6.7).
func TestModelErrorHidden(t *testing.T) {
	got := captureEvents(t)
	const token = "tok-model-test-9876"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		fmt.Fprintf(w, `{"error":{"message":"invalid api key %s"}}`, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	}))
	defer server.Close()
	s := testSettings(t, func(c config) {
		c["report"]["url"] = server.URL
		c["report"]["token"] = token
	})
	e := engineFor(t, s)
	defer e.close()
	response := send(e, "POST", "/api/test/vllm", "{}", nil)
	if response.Code != 502 || strings.Contains(response.Body.String(), token) || !strings.Contains(response.Body.String(), "invalid api key "+hidden) {
		t.Fatalf("%d %s", response.Code, response.Body)
	}
	failed := got.named("model.test_failed")
	if len(failed) != 1 || strings.Contains(fieldText(failed[0].Data["err"]), token) || !same(failed[0].Data["status"], 401) {
		t.Fatalf("failed: %+v", failed)
	}
}

func TestModelURLPasswordCompatibility(t *testing.T) {
	const user = "model-user"
	const password = "url-value-6248"
	var authorized bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotPassword, ok := r.BasicAuth()
		authorized = ok && gotUser == user && gotPassword == password
		respond(w, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "NIGHTAGENT_OK"}}}})
	}))
	defer server.Close()
	s := testSettings(t, func(c config) {
		c["report"]["url"] = urlWithPassword(t, server.URL, user, password)
		c["report"]["token"] = ""
	})
	if _, err := newReportModel(s).ask(context.Background(), "test", "Reply"); err != nil {
		t.Fatal(err)
	}
	if !authorized {
		t.Fatal("the model request did not retain URL credentials from existing configuration")
	}
}

func TestModelURLUserInfoFailures(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	address := listener.Addr().String()
	must(t, listener.Close())
	const decoded = "url/user-value-7359"
	const written = "url%2Fuser-value-7359"
	legacyURL := urlWithUser(t, "http://"+address, decoded)
	s := testSettings(t, func(c config) {
		c["report"]["url"] = legacyURL
		c["report"]["token"] = ""
	})
	wantHidden := func(name, text string) {
		t.Helper()
		if strings.Contains(text, decoded) || strings.Contains(text, written) || !strings.Contains(text, hidden) {
			t.Errorf("%s exposed model URL credentials: %s", name, text)
		}
	}

	_, err = newReportModel(s).summarize(context.Background(), "A short completed task.")
	if err == nil {
		t.Fatal("report unexpectedly reached the closed model address")
	}
	wantHidden("report", err.Error())

	e := engineFor(t, s)
	defer e.close()
	response := send(e, http.MethodPost, "/api/test/vllm", "{}", nil)
	if response.Code != http.StatusBadGateway {
		t.Fatalf("model test = %d: %s", response.Code, response.Body)
	}
	wantHidden("model test", response.Body.String())

	chat, _ := chatTestEngine(t, legacyURL, nil)
	response = chatTestPost(t, chat, chatTestAsk("action", nil))
	if response.Code != http.StatusBadGateway {
		t.Fatalf("Activity inquiry = %d: %s", response.Code, response.Body)
	}
	wantHidden("Activity inquiry", response.Body.String())

	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	output := captureOutput(t, func() {
		if doctorErr := doctor(context.Background(), s); doctorErr == nil {
			t.Fatal("doctor unexpectedly reached the closed model address")
		}
	})
	wantHidden("doctor", output)
}

// TestModelCall: send passes the reasoning effort in both forms, streams an
// answer part by part, and closes the connection when its caller gives up.
func TestModelCall(t *testing.T) {
	t.Run("reasoning_effort", func(t *testing.T) {
		var body map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			json.NewDecoder(r.Body).Decode(&body)
			respond(w, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "NIGHTAGENT_OK"}}}})
		}))
		defer server.Close()
		s := testSettings(t, func(c config) {
			c["report"]["url"] = server.URL
			c["report"]["reasoning_effort"] = "high"
		})
		_, err := newReportModel(s).ask(context.Background(), "test", "Reply")
		must(t, err)
		if fmt.Sprint(body["reasoning"]) != "map[effort:high]" || body["reasoning_effort"] != "high" {
			t.Fatalf("body: %v", body)
		}
	})
	t.Run("streamed", func(t *testing.T) {
		received := make(chan string, 4)
		var body map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n")
			w.(http.Flusher).Flush()
			if part := <-received; part != "Hel" { // the first part arrived before the second was sent
				t.Errorf("first part: %q", part)
			}
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"},\"finish_reason\":\"stop\"}]}\n\n")
			io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":2}}\n\ndata: [DONE]\n\n")
		}))
		defer server.Close()
		s := testSettings(t, func(c config) { c["report"]["url"] = server.URL })
		var parts []string
		reply, err := newReportModel(s).send(context.Background(), modelCall{purpose: "chat", input: map[string]any{"model": "test-model"}, onText: func(part string) {
			parts = append(parts, part)
			received <- part
		}})
		must(t, err)
		if strings.Join(parts, "|") != "Hel|lo" || reply.text != "Hello" || reply.finish != "stop" || reply.usage.PromptTokens != 5 || reply.usage.CompletionTokens != 2 || body["stream"] != true {
			t.Fatalf("parts %q, reply %+v, body %v", parts, reply, body)
		}
	})
	t.Run("the caller gives up", func(t *testing.T) {
		closed := make(chan struct{}, 1)
		clientGone := make(chan struct{}, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			closed <- struct{}{}
		}))
		t.Cleanup(func() {
			server.CloseClientConnections()
			server.Close()
		})
		s := testSettings(t, func(c config) { c["report"]["url"] = server.URL })
		ctx, cancel := context.WithCancel(context.Background())
		returned := make(chan error, 1)
		go func() {
			_, err := newReportModel(s).send(ctx, modelCall{purpose: "chat", input: map[string]any{"model": "test-model"}, onText: func(string) {
				cancel()
				select {
				case clientGone <- struct{}{}:
				default:
				}
			}})
			returned <- err
		}()
		select {
		case <-clientGone:
		case <-time.After(10 * time.Second):
			t.Fatal("the streamed answer did not reach the caller")
		}
		// Without request cancellation the server waits for its connection until
		// cleanup closes it, so this bound exposes a stalled cancellation.
		deadline := time.After(10 * time.Second)
		for returned != nil || closed != nil {
			select {
			case err := <-returned:
				if err == nil {
					t.Fatal("send went on")
				}
				returned = nil
			case <-closed:
				closed = nil
			case <-deadline:
				t.Fatal("the canceled call or its connection stayed open")
			}
		}
	})
}
