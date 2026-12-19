package main

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFakeModel(t *testing.T) {
	url := startStandinModel(t, "-window", standinWindow)
	plain := standinPrompt("What failed last night?", nil, "", standinActionTask)

	t.Run("tokenize", func(t *testing.T) {
		var reply struct {
			Count       int `json:"count"`
			MaxModelLen int `json:"max_model_len"`
		}
		status, raw := standinPost(t, url+"/tokenize", map[string]string{"model": "test", "prompt": "abcdefg"})
		if json.Unmarshal(raw, &reply); status != http.StatusOK || reply.Count != 3 || reply.MaxModelLen != 3000 {
			t.Fatalf("prompt form: %d %s", status, raw)
		}
		messages := []map[string]string{{"role": "user", "content": "abcd"}, {"role": "assistant", "content": "abcdefgh"}}
		status, raw = standinPost(t, url+"/tokenize", map[string]any{"model": "test", "messages": messages})
		if json.Unmarshal(raw, &reply); status != http.StatusOK || reply.Count != 2+3+16 || reply.MaxModelLen != 3000 {
			t.Fatalf("messages form: %d %s", status, raw)
		}
	})

	t.Run("no window, invalid", func(t *testing.T) {
		open := startStandinModel(t, "-invalid")
		_, raw := standinPost(t, open+"/tokenize", map[string]string{"prompt": "ab"})
		var reply map[string]int
		if json.Unmarshal(raw, &reply); reply["count"] != 1 || reply["max_model_len"] != 32768 {
			t.Fatalf("tokenize %s", raw)
		}
		standinComplete(t, open, standinChat(strings.Repeat("x", 12000)))
		if _, content := standinComplete(t, open, standinChat("Return only a JSON object.")); content != "This intentionally does not match the requested JSON." {
			t.Fatalf("summary with -invalid %q", content)
		}
	})

	t.Run("window", func(t *testing.T) {
		status, raw := standinPost(t, url+"/v1/chat/completions", standinChat(strings.Repeat("x", 9000)))
		var refusal map[string]any
		json.Unmarshal(raw, &refusal)
		want := map[string]any{"object": "error", "type": "BadRequestError", "param": nil, "code": float64(400),
			"message": "This model's maximum context length is 3000 tokens. However, you requested 3408 tokens (3008 in the messages, 400 in the completion). Please reduce the length of the messages or completion."}
		if status != http.StatusBadRequest || !reflect.DeepEqual(refusal, want) {
			t.Fatalf("status %d: %s", status, raw)
		}
		standinComplete(t, url, standinChat(strings.Repeat("x", 7000)))
	})

	t.Run("report", func(t *testing.T) {
		prompt := "Summarize the night. Return only a JSON object with these keys."
		reply, content := standinComplete(t, url, standinChat(prompt))
		if !json.Valid([]byte(content)) || !strings.Contains(content, "Overnight session summary") || reply.Choices[0].FinishReason != "stop" {
			t.Fatalf("summary %q", content)
		}
		wantStandinUsage(t, reply.Usage, prompt, content)
		if _, content := standinComplete(t, url, standinChat("Describe the night.")); content != "The test session ran to completion. Review the recorded state for any budget waits." {
			t.Fatalf("report text %q", content)
		}
	})

	t.Run("action", func(t *testing.T) {
		wantStandinReply(t, url, standinChat(plain, standinSchema), standinDefault)
		wantStandinReply(t, url, standinChat(plain), standinDefault)
		outside := standinPrompt("What failed?", []string{"- sql select 'BROKEN_JSON LOOP': 1 rows"}, "id\nBAD_SQL TOO_LONG", standinActionTask)
		wantStandinReply(t, url, standinChat(outside, standinSchema), standinDefault)
	})

	t.Run("notes", func(t *testing.T) {
		wantStandinReply(t, url, standinChat(standinPrompt("failed commands", nil, standinRows, standinNotesTask)), "The rows show a failed command [#2210].")
		wantStandinReply(t, url, standinChat(standinPrompt("failed commands", nil, "", standinNotesTask)), "nothing")
	})

	t.Run("why did", func(t *testing.T) {
		stages := []struct {
			work    []string
			results string
			want    string
		}{
			{nil, "", standinLoad},
			{standinWork[:1], "event | n\nsession.tool_failed | 9", `{"note":"","action":"sql","sql":"` + standinFailedSQL + `","target":"","question":""}`},
			{standinWork[:2], standinRows, `{"note":"","action":"read","sql":"","target":"2210","question":""}`},
			{standinWork, "Exit code 1\nnpm ERR! test failed", `{"note":"","action":"answer","sql":"","target":"","question":""}`},
		}
		for _, stage := range stages {
			wantStandinReply(t, url, standinChat(standinPrompt(standinWhy, stage.work, stage.results, standinActionTask), standinSchema), stage.want)
		}
	})

	t.Run("answer stream", func(t *testing.T) {
		answers := []struct {
			question string
			work     []string
			want     string
		}{
			{standinWhy, standinWork, "The step failed because a command failed, see [#2210]."},
			{standinWhy, standinWork[:2], "I could not find it."},
			{"What happened?", standinWork, "I could not find it."},
		}
		for _, answer := range answers {
			prompt := standinPrompt(answer.question, answer.work, "", standinAnswerTask)
			streamed := standinStreamCall(t, url, standinChat(prompt, standinStream))
			if streamed.contentType != "text/event-stream" {
				t.Fatalf("content type %q", streamed.contentType)
			}
			contents, rest := standinWords(t, streamed.events)
			wantStandinWords(t, contents, answer.want)
			wantStandinEnd(t, rest, "stop", standinStreamUsage(prompt, contents))
		}
		prompt := standinPrompt(standinWhy, nil, "", standinAnswerTask)
		contents, rest := standinWords(t, standinStreamCall(t, url, standinChat(prompt, map[string]any{"stream": true})).events)
		wantStandinWords(t, contents, "I could not find it.")
		wantStandinEnd(t, rest, "stop", nil)
	})

	t.Run("NO_SCHEMA", func(t *testing.T) {
		prompt := standinPrompt("Why did NO_SCHEMA fail?", nil, "", standinActionTask)
		status, raw := standinPost(t, url+"/v1/chat/completions", standinChat(prompt, standinSchema))
		var refusal map[string]any
		json.Unmarshal(raw, &refusal)
		want := map[string]any{"object": "error", "message": "response_format json_schema is not supported by this server", "type": "BadRequestError", "param": nil, "code": float64(400)}
		if status != http.StatusBadRequest || !reflect.DeepEqual(refusal, want) {
			t.Fatalf("status %d: %s", status, raw)
		}
		wantStandinReply(t, url, standinChat(prompt), standinLoad)
	})

	t.Run("THINK", func(t *testing.T) {
		wantStandinReply(t, url, standinChat(standinPrompt("THINK first", nil, "", standinActionTask), standinSchema), standinThink+standinDefault)
		wantStandinReply(t, url, standinChat(standinPrompt("THINK first", nil, "", standinActionTask)), standinThink+standinDefault)
		wantStandinReply(t, url, standinChat(standinPrompt("THINK", nil, standinRows, standinNotesTask)), standinThink+"The rows show a failed command [#2210].")
		wantStandinReply(t, url, standinChat("THINK. Describe the night."), standinThink+"The test session ran to completion. Review the recorded state for any budget waits.")
		prompt := standinPrompt("THINK about it", nil, "", standinAnswerTask)
		events := standinStreamCall(t, url, standinChat(prompt, standinStream)).events
		for _, event := range events[:2] {
			chunk := decodeStandinChunk(t, event)
			delta := chunk.Choices[0].Delta
			if delta["content"] != "" || delta["reasoning_content"] == "" || delta["reasoning"] != delta["reasoning_content"] {
				t.Fatalf("reasoning chunk %s", event)
			}
		}
		contents, rest := standinWords(t, events[2:])
		wantStandinWords(t, contents, "I could not find it.")
		wantStandinEnd(t, rest, "stop", standinStreamUsage(prompt, contents))
	})

	t.Run("action words", func(t *testing.T) {
		loop := `{"note":"again","action":"sql","sql":"select count(*) from logs","target":"","question":""}`
		words := []struct{ question, want string }{
			{"BROKEN_JSON", `{"note": "cut`},
			{"BAD_SQL", `{"note":"","action":"sql","sql":"selec * fro logs","target":"","question":""}`},
			{"LOOP", loop},
			{"Why did LOOP happen?", loop},
		}
		for _, word := range words {
			for _, work := range [][]string{nil, standinWork} {
				wantStandinReply(t, url, standinChat(standinPrompt(word.question, work, "", standinActionTask), standinSchema), word.want)
			}
		}
	})

	t.Run("TOO_LONG", func(t *testing.T) {
		prompt := standinPrompt("TOO_LONG", nil, "", standinActionTask)
		reply, content := standinComplete(t, url, standinChat(prompt, standinSchema))
		if content != `{"note":"this reply was cut at its limi` || reply.Choices[0].FinishReason != "length" {
			t.Fatalf("content %q finish %q", content, reply.Choices[0].FinishReason)
		}
		wantStandinUsage(t, reply.Usage, prompt, content)
		prompt = standinPrompt("TOO_LONG", nil, "", standinAnswerTask)
		contents, rest := standinWords(t, standinStreamCall(t, url, standinChat(prompt, standinStream)).events)
		if len(contents) == 0 {
			t.Fatal("no words before the cut")
		}
		wantStandinEnd(t, rest, "length", standinStreamUsage(prompt, contents))
	})

	t.Run("SLOW stream", func(t *testing.T) {
		words, arrived, ended := standinHangUp(t, url, standinChat(standinPrompt("SLOW", nil, "", standinAnswerTask), standinStream), 2)
		if words[0] != "I " || words[1] != "could " || arrived[0] < 400*time.Millisecond || arrived[1]-arrived[0] < 400*time.Millisecond {
			t.Fatalf("words %q at %v, want one every 500 ms", words, arrived)
		}
		if ended > time.Second {
			t.Fatalf("the stream went on for %v after the client left", ended)
		}
	})

	t.Run("SLOW reply", func(t *testing.T) {
		if _, _, ended := standinHangUp(t, url, standinChat(standinPrompt("SLOW", nil, "", standinActionTask), standinSchema), 0); ended > time.Second {
			t.Fatalf("the reply went on for %v after the client left", ended)
		}
		wantStandinReply(t, url, standinChat(plain, standinSchema), standinDefault)
	})

	t.Run("DROP", func(t *testing.T) {
		prompt := standinPrompt("DROP", nil, "", standinAnswerTask)
		contents, rest := standinWords(t, standinStreamCall(t, url, standinChat(prompt, standinStream)).events)
		wantStandinWords(t, contents, "I could not")
		if len(rest) != 0 {
			t.Fatalf("after the words came %q", rest)
		}
	})

	t.Run("NO_USAGE", func(t *testing.T) {
		status, raw := standinPost(t, url+"/v1/chat/completions", standinChat(standinPrompt("NO_USAGE", nil, "", standinActionTask), standinSchema))
		if status != http.StatusOK || strings.Contains(string(raw), "usage") || !strings.Contains(string(raw), `"finish_reason":"stop"`) {
			t.Fatalf("status %d: %s", status, raw)
		}
		prompt := standinPrompt("NO_USAGE", nil, "", standinAnswerTask)
		contents, rest := standinWords(t, standinStreamCall(t, url, standinChat(prompt, standinStream)).events)
		wantStandinWords(t, contents, "I could not find it.")
		wantStandinEnd(t, rest, "stop", nil)
	})

	t.Run("ERROR_LINE", func(t *testing.T) {
		prompt := standinPrompt("ERROR_LINE", nil, "", standinAnswerTask)
		contents, rest := standinWords(t, standinStreamCall(t, url, standinChat(prompt, standinStream)).events)
		wantStandinWords(t, contents, "I could")
		want := []string{`{"error":{"message":"internal server error","type":"InternalServerError","code":500}}`}
		if !reflect.DeepEqual(rest, want) {
			t.Fatalf("after the words came %q", rest)
		}
	})

	t.Run("calls", func(t *testing.T) {
		calls := func() []map[string]any {
			response, err := http.Get(url + "/calls")
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var list []map[string]any
			if err := json.NewDecoder(response.Body).Decode(&list); err != nil || list == nil {
				t.Fatalf("calls: %v", err)
			}
			return list
		}
		forget := func() {
			response, err := http.DefaultClient.Do(standinRequest(t, context.Background(), http.MethodDelete, url+"/calls", nil))
			if err != nil || response.StatusCode >= 300 {
				t.Fatalf("delete calls: %v", err)
			}
			response.Body.Close()
		}
		forget()
		prompts := []string{plain, standinPrompt("failed commands", nil, standinRows, standinNotesTask), standinPrompt(standinWhy, nil, "", standinAnswerTask), "Describe the night."}
		standinComplete(t, url, standinChat(prompts[0], standinSchema))
		standinComplete(t, url, standinChat(prompts[1]))
		standinStreamCall(t, url, standinChat(prompts[2], standinStream))
		standinComplete(t, url, standinChat(prompts[3]))
		list := calls()
		kinds := []string{"action", "notes", "answer", "other"}
		if len(list) != len(kinds) {
			t.Fatalf("%d calls: %v", len(list), list)
		}
		for i, call := range list {
			body, _ := call["body"].(map[string]any)
			messages, _ := body["messages"].([]any)
			if call["kind"] != kinds[i] || call["tokens"] != float64(standinTokens(prompts[i])) || call["max_tokens"] != float64(standinMaxTokens) ||
				call["has_schema"] != (i == 0) || call["stream"] != (i == 2) || len(messages) != 1 || messages[0].(map[string]any)["content"] != prompts[i] {
				t.Fatalf("call %d: %v", i, call)
			}
		}
		forget()
		if list := calls(); len(list) != 0 {
			t.Fatalf("calls after delete: %v", list)
		}
	})
}
