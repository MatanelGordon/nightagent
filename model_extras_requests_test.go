package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// rawCall is one request as the model server got it, byte for byte.
type rawCall struct {
	Path   string
	Header http.Header
	Body   string
}

// rawServer is a model server that keeps the raw requests. It answers with
// text, as a stream when it is asked for one.
type rawServer struct {
	mu       sync.Mutex
	url      string
	text     string // the answer of the model
	noSchema bool   // refuse response_format
	got      []rawCall
}

func newRawServer(t *testing.T, text string) *rawServer {
	t.Helper()
	raw := &rawServer{text: text}
	server := httptest.NewServer(raw)
	t.Cleanup(server.Close)
	raw.url = server.URL
	return raw
}

func (s *rawServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.got = append(s.got, rawCall{Path: r.URL.Path, Header: r.Header.Clone(), Body: string(body)})
	s.mu.Unlock()
	var sent struct {
		Stream bool
		Format json.RawMessage `json:"response_format"`
	}
	_ = json.Unmarshal(body, &sent)
	encoded, _ := json.Marshal(s.text)
	switch {
	case r.URL.Path == "/tokenize":
		_, _ = io.WriteString(w, `{"count":10}`)
	case s.noSchema && len(sent.Format) > 0:
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"response_format is not supported"}}`)
	case sent.Stream:
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\ndata: [DONE]\n\n", encoded)
	default:
		_, _ = fmt.Fprintf(w, `{"choices":[{"message":{"content":%s},"finish_reason":"stop"}]}`, encoded)
	}
}

func (s *rawServer) calls() []rawCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.got)
}

// chats are the calls of /v1/chat/completions.
func (s *rawServer) chats() []rawCall {
	return slices.DeleteFunc(s.calls(), func(c rawCall) bool { return c.Path != completions })
}

// modelExtraUses makes each kind of call that NightAgent sends to a model, and
// gives what the server got.
var modelExtraUses = map[string]func(t *testing.T, change func(config)) *rawServer{
	"report": func(t *testing.T, change func(config)) *rawServer {
		raw := newRawServer(t, testSummary)
		s := testSettings(t, func(c config) {
			c["report"]["url"], c["report"]["token"] = raw.url, "extras-model-token"
			change(c)
		})
		if _, err := newReportModel(s).summarize(context.Background(), "A short completed task."); err != nil {
			t.Fatal(err)
		}
		return raw
	},
	"test": func(t *testing.T, change func(config)) *rawServer {
		raw := newRawServer(t, "NIGHTAGENT_OK")
		s := testSettings(t, func(c config) {
			c["report"]["url"], c["report"]["token"] = raw.url, "extras-model-token"
			change(c)
		})
		if _, err := testModel(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		return raw
	},
	"draft": func(t *testing.T, change func(config)) *rawServer {
		raw := newRawServer(t, "NIGHTAGENT_OK")
		e := idleEngine(t, testSettings(t, func(c config) {
			c["report"]["url"], c["report"]["token"] = raw.url, "extras-model-token"
			change(c)
		}))
		testModelBody(t, e, `{"id":"default","kind":"openai","name":"Default model","uses":[],"fields":{}}`)
		return raw
	},
	"settings": func(t *testing.T, change func(config)) *rawServer {
		raw := newRawServer(t, `{"changes":[],"note":"Nothing to change."}`)
		e := assistEngine(t, raw.url, change)
		if status, reply := assistCall(t, e, map[string]any{"request": "Start later"}); status != http.StatusOK {
			t.Fatalf("the assistant answered %d: %+v", status, reply)
		}
		return raw
	},
	"mcp": func(t *testing.T, change func(config)) *rawServer {
		raw := newRawServer(t, `{"action":"answer","text":"Quiet."}`)
		e, read, _ := mcpTestEngine(t, func(c config) {
			c["report"]["url"], c["report"]["model"], c["report"]["token"] = raw.url, "helper", "extras-model-token"
			c["report"]["context_window"], c["report"]["reserved_output"] = 64000, 4096
			change(c)
		})
		e.model = newReportModel
		if answer, failed := asked(t, e, read, map[string]any{"request": "What is new?"}); failed {
			t.Fatalf("the MCP assistant: %v", answer)
		}
		return raw
	},
	"ask action": func(t *testing.T, change func(config)) *rawServer { return extrasAsk(t, "action", false, change) },
	"ask retry":  func(t *testing.T, change func(config)) *rawServer { return extrasAsk(t, "action", true, change) },
	"ask notes":  func(t *testing.T, change func(config)) *rawServer { return extrasAsk(t, "notes", false, change) },
	"ask answer": func(t *testing.T, change func(config)) *rawServer { return extrasAsk(t, "answer", false, change) },
}

func extrasAsk(t *testing.T, kind string, noSchema bool, change func(config)) *rawServer {
	t.Helper()
	raw := newRawServer(t, `{"note":"","action":"answer","sql":"","target":"","question":""}`)
	raw.noSchema = noSchema
	e, _ := chatTestEngine(t, raw.url, func(c config) {
		c["report"]["token"] = "extras-model-token"
		change(c)
	})
	if response := chatTestPost(t, e, chatTestAsk(kind, nil)); response.Code != http.StatusOK {
		t.Fatalf("Ask %s answered %d: %s", kind, response.Code, response.Body)
	}
	return raw
}

// TestModelExtrasDefaultBytes: with nothing set, every kind of request is what
// it was before the feature, byte for byte.
func TestModelExtrasDefaultBytes(t *testing.T) {
	standard := []string{"Accept-Encoding", "Authorization", "Content-Length", "Content-Type", "User-Agent"}
	dump := os.Getenv("MODEL_EXTRAS_DUMP") // a folder, to compare two builds by hand
	for name, use := range modelExtraUses {
		t.Run(name, func(t *testing.T) {
			calls := use(t, func(c config) {}).calls()
			if len(calls) == 0 {
				t.Fatal("the server got no call")
			}
			for i, call := range calls {
				var compact bytes.Buffer
				must(t, json.Compact(&compact, []byte(call.Body)))
				if call.Body != compact.String() {
					t.Errorf("call %d: the body is not written as json.Marshal does: %q", i, call.Body)
				}
				if names := slices.Sorted(maps.Keys(call.Header)); !slices.Equal(names, standard) {
					t.Errorf("call %d: the headers are %v, want %v", i, names, standard)
				}
				if dump != "" {
					call.Header.Del("User-Agent")
					text := fmt.Sprintf("%s\n%v\n%s\n", call.Path, call.Header, call.Body)
					must(t, os.WriteFile(filepath.Join(dump, fmt.Sprintf("%s-%d", strings.ReplaceAll(name, " ", "-"), i)), []byte(text), 0600))
				}
			}
		})
	}
	calls := modelExtraUses["test"](t, func(config) {}).calls()
	const want = `{"max_tokens":350,"messages":[{"content":"Reply with exactly NIGHTAGENT_OK.","role":"user"}],"model":"test-model","temperature":0.2}`
	if len(calls) != 1 || calls[0].Body != want || calls[0].Header.Get("Authorization") != "Bearer extras-model-token" {
		t.Errorf("the test call is %+v, want the body %s", calls, want)
	}
}

// TestModelExtrasLeaveOwnBytes: a body that json.Marshal wrote in the order of
// its struct is sent in that order, so nothing decodes it on the way.
func TestModelExtrasLeaveOwnBytes(t *testing.T) {
	raw := newRawServer(t, "ok")
	input := struct {
		Zulu  string  `json:"zulu"`
		Alpha float64 `json:"alpha"`
	}{"<&>", 1}
	for _, config := range []modelConfig{{URL: raw.url}, {URL: raw.url, ExtraHeaders: map[string]string{}}} {
		response, err := newModelClient(config).post(context.Background(), completions, input)
		must(t, err)
		_ = response.Body.Close()
	}
	want, err := json.Marshal(input)
	must(t, err)
	for _, call := range raw.calls() {
		if call.Body != string(want) {
			t.Errorf("the body is %q, want %q", call.Body, want)
		}
	}
}

// TestModelExtrasReachEveryUse: the headers go with every request, and the body
// goes into every chat request and never into /tokenize.
func TestModelExtrasReachEveryUse(t *testing.T) {
	const extra = `{"top_k":20,"seed":12345678901234567890123,"ratio":1.0,"temperature":1e0,"max_tokens":null,"chat_template_kwargs":{"enable_thinking":false}}`
	for name, use := range modelExtraUses {
		t.Run(name, func(t *testing.T) {
			raw := use(t, func(c config) {
				c["report"]["extra_headers"] = map[string]string{"X-Gateway-Key": "gateway-value-5150", "authorization": "Basic bmlnaHQ6bmlnaHQ="}
				c["report"]["extra_body"] = extra
			})
			for i, call := range raw.calls() {
				if got := call.Header.Values("X-Gateway-Key"); !slices.Equal(got, []string{"gateway-value-5150"}) {
					t.Errorf("call %d of %s has the gateway header %v", i, call.Path, got)
				}
				if got := call.Header.Values("Authorization"); !slices.Equal(got, []string{"Basic bmlnaHQ6bmlnaHQ="}) {
					t.Errorf("call %d of %s has Authorization %v", i, call.Path, got)
				}
				if call.Header.Get("Content-Type") != "application/json" {
					t.Errorf("call %d has the content type %q", i, call.Header.Get("Content-Type"))
				}
				var body map[string]json.RawMessage
				must(t, json.Unmarshal([]byte(call.Body), &body))
				if call.Path != completions {
					if _, has := body["top_k"]; has {
						t.Errorf("call %d: %s got the extra body: %s", i, call.Path, call.Body)
					}
					continue
				}
				for key, want := range map[string]string{"top_k": "20", "seed": "12345678901234567890123", "ratio": "1.0", "temperature": "1e0", "chat_template_kwargs": `{"enable_thinking":false}`, "max_tokens": ""} {
					if string(body[key]) != want {
						t.Errorf("call %d: %s is %q, want %q", i, key, body[key], want)
					}
				}
				if len(body["model"]) == 0 || len(body["messages"]) == 0 {
					t.Errorf("call %d lost its own fields: %s", i, call.Body)
				}
			}
			if len(raw.chats()) == 0 {
				t.Error("no chat request arrived")
			}
			if name == "ask retry" && len(raw.chats()) != 2 {
				t.Errorf("%d chat requests, want the call and its retry", len(raw.chats()))
			}
			if tokenizes := len(raw.calls()) - len(raw.chats()); tokenizes == 0 && (name == "report" || strings.HasPrefix(name, "ask ")) {
				t.Error("no /tokenize request arrived")
			}
		})
	}
}

// TestModelExtrasRedirect: a model server that answers with a redirect is not
// followed, so the headers reach no other host.
func TestModelExtrasRedirect(t *testing.T) {
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		other := newRawServer(t, "NIGHTAGENT_OK")
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.url+r.URL.Path, status)
		}))
		t.Cleanup(first.Close)
		model := newModelClient(modelConfig{URL: first.URL, Model: "lab", ReservedOutput: 10, CharsPerToken: 3, ExtraHeaders: map[string]string{"X-Gateway-Key": "gateway-value-5150"}})
		_, err := model.ask(context.Background(), "test", "Hello")
		var failure *modelError
		if !errors.As(err, &failure) || failure.Status != status {
			t.Errorf("a %d gave %v", status, err)
		}
		model.tokens(context.Background(), "Hello")
		if calls := other.calls(); len(calls) != 0 {
			t.Errorf("a %d sent %d requests to the other host", status, len(calls))
		}
	}
}

// TestModelExtrasHiddenInErrors: a server that repeats the headers in its error
// shows none of them, in an answer, in a stream and in a failed connection.
func TestModelExtrasHiddenInErrors(t *testing.T) {
	headers := map[string]string{"X-Tenant": "prod", "X-Gateway-Key": `quoted"value-5150`, "Authorization": "Custom credential-5150"}
	echo := "no access for prod, quoted\"value-5150 or credential-5150"
	stream := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprintf(w, "data: {\"error\":{\"message\":%s}}\n\n", encodeJSON(echo, false))
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprintf(w, `{"error":{"message":%s}}`, encodeJSON(echo, false))
	}))
	t.Cleanup(server.Close)
	model := newModelClient(modelConfig{URL: server.URL, Model: "lab", ExtraHeaders: headers})
	for _, c := range []struct {
		name   string
		stream bool
		onText func(string)
	}{{"answer", false, nil}, {"stream", true, func(string) {}}} {
		stream = c.stream
		_, err := model.send(context.Background(), modelCall{purpose: "test", input: map[string]any{"model": "lab"}, onText: c.onText})
		if err == nil || !strings.Contains(err.Error(), "no access for [hidden]") {
			t.Fatalf("%s: %v", c.name, err)
		}
		for _, secret := range []string{"prod", "value-5150", "credential-5150"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: the error shows %s: %v", c.name, secret, err)
			}
		}
	}
	model.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New(echo) })
	_, err := model.ask(context.Background(), "test", "Hello")
	if err == nil || strings.Contains(err.Error(), "prod") || strings.Contains(err.Error(), "5150") {
		t.Errorf("a failed connection: %v", err)
	}
}
