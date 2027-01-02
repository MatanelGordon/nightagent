package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func settingsText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	must(t, err)
	return string(b)
}

func TestModelExtrasBodyMerge(t *testing.T) {
	const own = `{"max_tokens":350,"messages":[{"role":"user","content":"<Hi>"}],"model":"m","reasoning":{"effort":"low"},"reasoning_effort":"low","temperature":0.2}`
	const rest = `"messages":[{"role":"user","content":"\u003cHi\u003e"}],"model":"m"`
	for _, c := range []struct{ name, extra, want string }{
		{"added", `{"top_k":20,"stop":["a"],"Temperature":1}`, `{"Temperature":1,"max_tokens":350,` + rest + `,"reasoning":{"effort":"low"},"reasoning_effort":"low","stop":["a"],"temperature":0.2,"top_k":20}`},
		{"wins", `{"temperature":1.0,"max_tokens":9,"reasoning_effort":"high"}`, `{"max_tokens":9,` + rest + `,"reasoning":{"effort":"low"},"reasoning_effort":"high","temperature":1.0}`},
		{"deep", `{"reasoning":{"max_tokens":5,"more":{"a":1}}}`, `{"max_tokens":350,` + rest + `,"reasoning":{"effort":"low","max_tokens":5,"more":{"a":1}},"reasoning_effort":"low","temperature":0.2}`},
		{"deep wins", `{"reasoning":{"effort":{"level":3}}}`, `{"max_tokens":350,` + rest + `,"reasoning":{"effort":{"level":3}},"reasoning_effort":"low","temperature":0.2}`},
		{"list replaces", `{"reasoning":["high"]}`, `{"max_tokens":350,` + rest + `,"reasoning":["high"],"reasoning_effort":"low","temperature":0.2}`},
		{"object replaces a value", `{"temperature":{"a":1}}`, `{"max_tokens":350,` + rest + `,"reasoning":{"effort":"low"},"reasoning_effort":"low","temperature":{"a":1}}`},
		{"null leaves out", `{"max_tokens":null,"max_completion_tokens":4096,"temperature":null,"reasoning":null,"reasoning_effort":null}`, `{"max_completion_tokens":4096,` + rest + `}`},
		{"null is sent", `{"top_k":null,"reasoning":{"effort":null},"MAX_TOKENS":null}`, `{"MAX_TOKENS":null,"max_tokens":350,` + rest + `,"reasoning":{"effort":null},"reasoning_effort":"low","temperature":0.2,"top_k":null}`},
		{"digits", `{"seed":12345678901234567890123,"a":1.0,"b":1e400,"c":-0.0,"d":[1E+2]}`, `{"a":1.0,"b":1e400,"c":-0.0,"d":[1E+2],"max_tokens":350,` + rest + `,"reasoning":{"effort":"low"},"reasoning_effort":"low","seed":12345678901234567890123,"temperature":0.2}`},
		{"none", ``, own},
	} {
		got, err := withExtraBody([]byte(own), c.extra)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %v\n got %s\nwant %s", c.name, err, got, c.want)
		}
	}
	// The order inside a value of NightAgent stays: it is the order of a structured answer.
	if got, err := withExtraBody([]byte(`{"response_format":{"z":{"y":1,"b":2},"a":3},"model":"m"}`), `{"top_k":{"z":1,"a":2}}`); err != nil || string(got) != `{"model":"m","response_format":{"z":{"y":1,"b":2},"a":3},"top_k":{"z":1,"a":2}}` {
		t.Errorf("the order changed: %s, %v", got, err)
	}
	// null for a field that NightAgent did not send leaves it out too.
	if got, err := withExtraBody([]byte(`{"model":"m"}`), `{"reasoning":null}`); err != nil || string(got) != `{"model":"m"}` {
		t.Errorf("null without a field: %s, %v", got, err)
	}
}

func nested(levels int) string {
	return `{"a":` + strings.Repeat("[", levels-1) + strings.Repeat("]", levels-1) + `}`
}

func TestModelExtrasBodyRules(t *testing.T) {
	sized := func(n int) string { return `{"a":"` + strings.Repeat("x", n-8) + `"}` }
	cases := []struct{ name, text, want string }{
		{"object", `{"top_k":20}`, ""},
		{"nothing", "", ""},
		{"spaces around", "  {\"top_k\":20}\n", ""},
		{"same word deeper", `{"chat":{"model":"x","N":1}}`, ""},
		{"a list", `[1]`, "JSON object"},
		{"a number", `5`, "JSON object"},
		{"null", `null`, "JSON object"},
		{"words", `top_k`, "JSON object"},
		{"cut off", `{"top_k":`, "JSON object"},
		{"two objects", `{"a":1}{"b":2}`, "JSON object"},
		{"something after", `{"a":1} x`, "JSON object"},
		{"double key", `{"a":1,"b":2,"a":3}`, `"a"`},
		{"double key by an escape", `{"a":1,"\u0061":3}`, `"a"`},
		{"double key deeper", `{"l":[{"b":{"c":1,"c":2}}]}`, `"c"`},
		{"deepest", nested(32), ""},
		{"too deep", nested(33), "32"},
		{"far too deep", nested(6000), "32"},
		{"longest", sized(16384), ""},
		{"too long", sized(16385), "16384"},
	}
	for _, key := range []string{"model", "messages", "stream", "stream_options", "response_format", "n"} {
		for _, key := range []string{key, strings.ToUpper(key), strings.ToUpper(key[:1]) + key[1:]} {
			cases = append(cases, struct{ name, text, want string }{"refused " + key, `{"top_k":1,"` + key + `":null}`, key})
		}
	}
	// A server that folds case reads the long s and the Kelvin sign as letters.
	cases = append(cases, struct{ name, text, want string }{"refused long s", `{"ſtream":true}`, "ſtream"})
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { throughDoors(t, "extra_body", c.text, c.want) })
	}
	spaced := func(n int) string { return `{"a":` + strings.Repeat(" ", n) + `1}` }
	if text, err := parseExtraBody(spaced(20000)); err != nil || text != "{\n  \"a\": 1\n}" {
		t.Errorf("spaces count for the limit: %q, %v", text, err)
	}
	if _, err := parseExtraBody(spaced(extraBodyTextBytes)); err == nil || !strings.Contains(err.Error(), "16384") {
		t.Errorf("a megabyte of spaces: %v", err)
	}
	if _, err := parseExtraBody("{\"a\":\"\xff\"}"); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Errorf("broken UTF-8: %v", err)
	}
	for _, door := range []string{"models API", "settings API"} { // A browser would lose digits.
		if err := extraDoors[door](t, "extra_body", map[string]any{"top_k": 1}); err == nil || !strings.Contains(err.Error(), "extra_body: must be text") {
			t.Errorf("%s with an object: %v", door, err)
		}
	}
}

// TestModelExtrasBodyYAML: a plain mapping becomes the JSON text that it says,
// and what JSON cannot write is refused.
func TestModelExtrasBodyYAML(t *testing.T) {
	load := func(body string) (string, error) {
		s, err := loadModelSettings(t, extraLab+"    extra_body: "+body+"\n")
		if err != nil {
			return "", err
		}
		model, _ := s.modelNamed("lab")
		return strings.Join(strings.Fields(model.ExtraBody), ""), nil
	}
	for body, want := range map[string]string{
		`{b: 1, a: 2}`: `{"b":1,"a":2}`,
		`{seed: 12345678901234567890123, x: 1.0, y: 1e400, z: -0.0, w: 1E+2}`: `{"seed":12345678901234567890123,"x":1.0,"y":1e400,"z":-0.0,"w":1E+2}`,
		`{a: yes, b: "5", c: '1.0', d: !!str 7, e: True, f: ~, g: }`:          `{"a":"yes","b":"5","c":"1.0","d":"7","e":true,"f":null,"g":null}`,
		`{a: [1, {b: "x\ty"}], c: {}, d: []}`:                                 `{"a":[1,{"b":"x\ty"}],"c":{},"d":[]}`,
		`{a: &x {k: 1.0}, b: *x, c: &n 7.0, d: *n}`:                           `{"a":{"k":1.0},"b":{"k":1.0},"c":7.0,"d":7.0}`,
		`{"<<": 1, "": 2}`: `{"<<":1,"":2}`,
		`{}`:               "",
		``:                 "",
	} {
		if got, err := load(body); err != nil || got != want {
			t.Errorf("%s = %s, %v, want %s", body, got, err, want)
		}
	}
	for _, body := range []string{`{a: .nan}`, `{a: .inf}`, `{a: -.inf}`, `{a: 0x1F}`, `{a: 0o17}`, `{a: 1_000}`, `{a: 007}`, `{a: +1}`, `{a: .5}`, `{a: 1.}`, `{a: 2024-01-01}`, `{a: !!binary aGk=}`, `{a: !own 1}`, `{a: !!set {b}}`,
		`{<<: {a: 1}}`, `{a: {<<: {b: 1}}}`, `{1: a}`, `{1e400: a}`, `{true: a}`, `{~: a}`, `{[a]: b}`, `{a: 1, a: 2}`, `{a: 1, "a": 2}`, `{Model: x}`, `[1]`, `5`} {
		if got, err := load(body); err == nil || !strings.HasPrefix(err.Error(), "models.lab.extra_body: ") && !strings.Contains(err.Error(), "already defined") {
			t.Errorf("%s = %q, %v", body, got, err)
		}
	}

	// An entry can take its body from another entry.
	s, err := loadModelSettings(t, "models:\n  - &base {id: lab, kind: openai, url: http://lab.example, model: lab, extra_body: &body {seed: 1.0}}\n  - {<<: *base, id: two}\n  - {id: three, kind: openai, url: http://lab.example, model: lab, extra_body: *body}\n")
	must(t, err)
	for _, model := range s.modelList() {
		if model.ExtraBody != "{\n  \"seed\": 1.0\n}" {
			t.Errorf("%s has the body %q", model.ID, model.ExtraBody)
		}
	}

	laugh := "a0: &a0 [1,1,1,1,1,1,1,1,1]"
	for i := 1; i < 30; i++ {
		laugh += fmt.Sprintf(", a%d: &a%d [%s]", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d,", i-1), 9), ","))
	}
	start := time.Now()
	if _, err := load("{" + laugh + "}"); err == nil || !strings.Contains(err.Error(), "16384") || time.Since(start) > 2*time.Second {
		t.Errorf("a billion laughs: %v after %s", err, time.Since(start))
	}
	if _, err := load("&a {x: *a}"); err == nil {
		t.Error("a body inside itself was taken")
	}
}

// TestModelExtrasFileIsReadable: a person can read and change the saved body.
func TestModelExtrasFileIsReadable(t *testing.T) {
	entry := "url: http://lab.example\n    model: m\n    extra_body: {seed: 1, text: \"\u00e9 #: '\\\"\"}\n"
	e := modelsAPIEngine(t, "report:\n    "+entry+"models:\n  - id: lab\n    kind: openai\n    "+entry)
	if status, _, _, answer := modelRequest(t, e, http.MethodPut, "/api/settings", `{"budget":{"max_retries":7}}`, ""); status != http.StatusOK {
		t.Fatalf("save = %d: %s", status, answer)
	}
	if content := settingsText(t, e.s.file); strings.Count(content, "extra_body: |-\n") != 2 || strings.Count(content, "\"text\": \"\u00e9 #: '\\\"\"") != 2 {
		t.Errorf("the bodies are not multi-line texts:\n%s", content)
	}
}

// TestModelExtrasRoundTrip: what the file says goes through a save of another
// setting, a read and a request without losing a digit or a letter.
func TestModelExtrasRoundTrip(t *testing.T) {
	const body = `{"seed":12345678901234567890123,"ratio":1.0,"huge":1e400,"text":"<é 😀 \u00e9 \" \\ \u2028 \t#: '>","b":1,"a":null}`
	const mapping = `{seed: 12345678901234567890123, ratio: 1.0, huge: 1e400, text: "<é 😀 \u00e9 \" \\ \u2028 \t#: '>", b: 1, a: ~}`
	for name, text := range map[string]string{"text": "'" + strings.ReplaceAll(body, "'", "''") + "'", "mapping": mapping} {
		t.Run(name, func(t *testing.T) {
			raw := newRawServer(t, "NIGHTAGENT_OK")
			entry := "extra_headers: {X-Tenant: '007', X-Odd: '#a: \"b\"'}\n"
			e := modelsAPIEngine(t, "report:\n  url: "+raw.url+"\n  model: m\n  "+entry+"  extra_body: "+text+"\nmodels:\n  - id: lab\n    kind: openai\n    url: "+raw.url+"\n    model: lab\n    "+entry+"    extra_body: "+text+"\n")
			if status, _, _, answer := modelRequest(t, e, http.MethodPut, "/api/settings", `{"budget":{"max_retries":7}}`, ""); status != http.StatusOK {
				t.Fatalf("save = %d: %s", status, answer)
			}
			content := settingsText(t, e.s.file)
			if strings.Count(content, "extra_body: ") != 2 {
				t.Errorf("the file does not have both bodies:\n%s", content)
			}
			again, err := loadSettings(e.s.file)
			must(t, err)
			for _, id := range []string{defaultModelID, "lab"} {
				before, _ := e.s.modelNamed(id)
				after, _ := again.modelNamed(id)
				if before.ExtraBody != after.ExtraBody || fmt.Sprint(before.ExtraHeaders) != fmt.Sprint(after.ExtraHeaders) || after.ExtraHeaders["X-Tenant"] != "007" {
					t.Errorf("%s changed from %+v to %+v", id, before, after)
				}
				if _, err := newModelClient(after).ask(t.Context(), "test", "Hi"); err != nil {
					t.Fatal(err)
				}
			}
			for _, call := range raw.calls() {
				for _, want := range []string{`"seed":12345678901234567890123`, `"ratio":1.0`, `"huge":1e400`, `"a":null`} {
					if !strings.Contains(call.Body, want) {
						t.Errorf("the request lacks %s: %s", want, call.Body)
					}
				}
				var sent struct{ Text string }
				must(t, json.Unmarshal([]byte(call.Body), &sent))
				if sent.Text != "<é 😀 é \" \\ \u2028 \t#: '>" {
					t.Errorf("the text arrived as %q", sent.Text)
				}
				if call.Header.Get("X-Odd") != `#a: "b"` || call.Header.Get("X-Tenant") != "007" {
					t.Errorf("the headers arrived as %v", call.Header)
				}
			}
		})
	}
}

// TestModelExtrasLongBodyRoundTrip: the indent of the saved text can make it
// longer than the limit, and it must still be read and sent back.
func TestModelExtrasLongBodyRoundTrip(t *testing.T) {
	compact := `{"a":[` + strings.TrimSuffix(strings.Repeat("1,", 8000), ",") + `]}`
	e := modelsAPIEngine(t, "report:\n  extra_body: '"+compact+"'\n")
	text := e.s.str("report", "extra_body")
	if len(text) <= 16384 {
		t.Fatalf("the text has only %d bytes", len(text))
	}
	if status, _, _, answer := modelRequest(t, e, http.MethodPut, "/api/settings", fmt.Sprintf(`{"report":{"extra_body":%s}}`, encodeJSON(text, false)), ""); status != http.StatusOK {
		t.Fatalf("the text sent back = %d: %.200s", status, answer)
	}
	again, err := loadSettings(e.s.file)
	must(t, err)
	if again.str("report", "extra_body") != text {
		t.Error("the text changed in the file")
	}
}

// TestModelExtrasLegacyFile: an older release refuses a setting that it does
// not know, so a file gets the two only when they are set.
func TestModelExtrasLegacyFile(t *testing.T) {
	requests := []modelTestRequest{}
	server := modelTestServer(t, &requests)
	for _, entry := range []string{"", "    extra_headers: {}\n    extra_body: {}\n"} {
		e := modelsAPIEngine(t, "report:\n  url: "+server.URL+"\n  model: m\nmodels:\n  - id: lab\n    kind: openai\n    url: http://lab.example\n    model: lab\n"+entry)
		for path, body := range map[string]string{
			"/api/settings":                 `{"budget":{"max_retries":7}}`,
			"/api/models/lab":               `{"id":"lab","kind":"openai","name":"Lab","uses":[],"fields":{"extra_headers":{},"extra_body":"{}"}}`,
			"/api/models/" + defaultModelID: `{"id":"default","kind":"openai","name":"Mine","uses":[],"fields":{}}`,
		} {
			if status, _, _, raw := modelRequest(t, e, http.MethodPut, path, body, map[bool]string{true: modelTag(t, e)}[path != "/api/settings"]); status != http.StatusOK {
				t.Fatalf("%s = %d: %s", path, status, raw)
			}
			if content := settingsText(t, e.s.file); strings.Contains(content, "extra_h") || strings.Contains(content, "extra_b") {
				t.Errorf("%s wrote an extra that is not set:\n%s", path, content)
			}
		}
	}
}
