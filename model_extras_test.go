package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// extraDoors are the ways by which an extra reaches the settings. Each gives
// the error of a refused value. A value is written as JSON, as the environment
// and the API get it, and as YAML in a file.
var extraDoors = map[string]func(t *testing.T, key string, value any) error{
	"models file": func(t *testing.T, key string, value any) error {
		return extraInFile(t, map[string]any{"models": []any{map[string]any{"id": "lab", "kind": "openai", "url": "http://lab.example", "model": "lab", key: value}}})
	},
	"report file": func(t *testing.T, key string, value any) error {
		return extraInFile(t, map[string]any{"report": map[string]any{key: value}})
	},
	"models environment": func(t *testing.T, key string, value any) error {
		t.Setenv("NIGHTAGENT_MODEL_LAB_"+strings.ToUpper(key), extraEnvironment(value))
		_, err := loadModelSettings(t, extraLab)
		return err
	},
	"report environment": func(t *testing.T, key string, value any) error {
		t.Setenv("NIGHTAGENT_REPORT_"+strings.ToUpper(key), extraEnvironment(value))
		_, err := loadModelSettings(t, "")
		return err
	},
	"models API": func(t *testing.T, key string, value any) error {
		body := fmt.Sprintf(`{"id":"lab","kind":"openai","name":"Lab","uses":[],"fields":{"url":"http://127.0.0.1:1",%q:%s}}`, key, encodeJSON(value, false))
		return extraAnswer(modelRequest(t, modelsAPIEngine(t, extraLab), http.MethodPost, "/api/models/test", body, ""))
	},
	"settings API": func(t *testing.T, key string, value any) error {
		return extraAnswer(modelRequest(t, modelsAPIEngine(t, ""), http.MethodPut, "/api/settings", fmt.Sprintf(`{"report":{%q:%s}}`, key, encodeJSON(value, false)), ""))
	},
}

const extraLab = "models:\n  - id: lab\n    kind: openai\n    url: http://lab.example\n    model: lab\n"

func extraInFile(t *testing.T, document map[string]any) error {
	t.Helper()
	b, err := yaml.Marshal(document)
	must(t, err)
	_, err = loadModelSettings(t, string(b))
	return err
}

func extraEnvironment(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return string(encodeJSON(value, false))
}

func extraAnswer(status int, _ http.Header, answer map[string]any, _ string) error {
	if status == http.StatusOK {
		return nil
	}
	return errors.New(fmt.Sprint(answer["error"]))
}

// throughDoors tries a value at every door. A refusal must start with the
// setting, contain want and never show a secret; want "" is no refusal.
func throughDoors(t *testing.T, key string, value any, want string, secrets ...string) {
	t.Helper()
	for _, door := range slices.Sorted(maps.Keys(extraDoors)) {
		t.Run(door, func(t *testing.T) {
			err := extraDoors[door](t, key, value)
			if want == "" {
				if err != nil {
					t.Errorf("refused: %v", err)
				}
				return
			}
			setting := "report." + key
			if strings.HasPrefix(door, "models") {
				setting = "models.lab." + key
			}
			if err == nil || !strings.HasPrefix(err.Error(), setting) || !strings.Contains(err.Error(), want) {
				t.Fatalf("the refusal is %v, want %s and %q", err, setting, want)
			}
			for _, secret := range secrets {
				if secret != "" && strings.Contains(err.Error(), secret) {
					t.Errorf("the refusal shows the value: %v", err)
				}
			}
		})
	}
}

func TestModelExtrasHeaderRules(t *testing.T) {
	const value = "gateway-value-5150"
	long := func(n int) string { return strings.Repeat("v", n) }
	many := func(n int) map[string]string {
		headers := map[string]string{}
		for i := range n {
			headers[fmt.Sprintf("X-%d", i)] = value
		}
		return headers
	}
	type rule struct {
		name    string
		headers map[string]string
		want    string
	}
	rules := []rule{
		{"plain", map[string]string{"X-Tenant": "night", "X-Gateway-Key": value}, ""},
		{"one character, tab inside, all marks", map[string]string{"x": "v", "X-Tab": "a\tb", "!#$%&'*+-.^_`|~09azAZ": "~ !\"{}:"}, ""},
		{"Authorization", map[string]string{"Authorization": "Bearer " + value}, ""},
		{"longest name", map[string]string{strings.Repeat("n", 100): value}, ""},
		{"name too long", map[string]string{strings.Repeat("n", 101): value}, "1 to 100"},
		{"longest value", map[string]string{"X-A": long(8192)}, ""},
		{"value too long", map[string]string{"X-A": long(8193)}, "8192"},
		{"most headers", many(32), ""},
		{"too many headers", many(33), "32"},
		{"most bytes", map[string]string{"A": long(8192), "B": long(8190)}, ""},
		{"too many bytes", map[string]string{"A": long(8192), "B": long(8191)}, "16384"},
		{"two cases", map[string]string{"X-Key": value, "x-key": value}, "twice"},
		{"no name", map[string]string{"": value}, "1 to 100"},
		{"no value", map[string]string{"X-A": ""}, "X-A"},
	}
	for _, name := range []string{"X Key", "X-Key:", "X-Key\r\nX-Evil", "X\nKey", "X-Kéy", "X-\x00", "X(1)", "X/1", "\"X\"", "X@1", " X", "X\t"} {
		rules = append(rules, rule{fmt.Sprintf("name %q", name), map[string]string{name: value}, "1 to 100"})
	}
	for _, name := range []string{"Host", "Content-Length", "Content-Type", "Content-Encoding", "Transfer-Encoding", "Connection", "Keep-Alive", "Accept-Encoding", "Upgrade", "HTTP2-Settings", "TE", "Trailer", "Expect", "Proxy-Authorization", "Proxy-Connection", "Proxy-Anything"} {
		for _, name := range []string{name, strings.ToUpper(name), strings.ToLower(name)} {
			rules = append(rules, rule{"refused " + name, map[string]string{name: value}, name})
		}
	}
	for _, bad := range []string{value + "\r\nX-Evil: 1", value + "\n", "\r" + value, value + "\x00", value + "\x1f", value + "\x7f", value + "é", " " + value, value + " ", "\t" + value, value + "\t", maskedSecret + value} {
		rules = append(rules, rule{fmt.Sprintf("value %q", bad), map[string]string{"X-A": bad}, "X-A"})
	}
	for _, c := range rules {
		t.Run(c.name, func(t *testing.T) { throughDoors(t, "extra_headers", c.headers, c.want, value) })
	}
}

// TestModelExtrasHeaderTexts: a value that is not text is refused, because 007
// would become 7, and a name that is there twice is never dropped.
func TestModelExtrasHeaderTexts(t *testing.T) {
	for _, value := range []string{"007", "5150", "true", "1.50", "2024-01-01", "", "[gateway-value]", "{a: gateway-value}"} {
		for prefix, text := range map[string]string{
			"report.extra_headers":     "report:\n  extra_headers:\n    X-A: " + value + "\n",
			"models.lab.extra_headers": extraLab + "    extra_headers:\n      X-A: " + value + "\n",
		} {
			_, err := loadModelSettings(t, text)
			if err == nil || !strings.HasPrefix(err.Error(), prefix+": ") || !strings.Contains(err.Error(), "X-A must be text: put it in quotes") || value != "" && strings.Contains(err.Error(), value) {
				t.Errorf("%s %s: %v", prefix, value, err)
			}
		}
	}
	s, err := loadModelSettings(t, "report:\n  extra_headers:\n    X-A: '007'\n    X-B: yes\n")
	must(t, err)
	if got := s.stored["report"]["extra_headers"]; fmt.Sprint(got) != "map[X-A:007 X-B:yes]" {
		t.Errorf("headers = %v", got)
	}
	for _, text := range []string{"5150", "[1]", "gateway-value-5150", "{1: gateway-value-5150}"} {
		if _, err := loadModelSettings(t, "report:\n  extra_headers: "+text+"\n"); err == nil || !strings.HasPrefix(err.Error(), "report.extra_headers: ") || strings.Contains(err.Error(), "5150") {
			t.Errorf("extra_headers %s: %v", text, err)
		}
	}

	for name, raw := range map[string]string{
		"same name": `{"X-Key":"first-value","X-Key":"second-value"}`,
		"two cases": `{"X-Key":"first-value","x-KEY":"second-value"}`,
		"number":    `{"X-Key":5150}`, "flag": `{"X-Key":true}`, "null": `{"X-Key":null}`, "object": `{"X-Key":{"a":"first-value"}}`,
		"list": `["first-value"]`, "text": `"first-value"`,
	} {
		for _, door := range []string{"models environment", "report environment", "models API", "settings API"} {
			t.Run(name+" "+door, func(t *testing.T) {
				err := extraDoors[door](t, "extra_headers", json.RawMessage(raw))
				if err == nil || !strings.Contains(err.Error(), ".extra_headers") || strings.Contains(err.Error(), "-value") || strings.Contains(err.Error(), "5150") {
					t.Errorf("the refusal is %v", err)
				}
			})
		}
	}
	// YAML quotes an unknown anchor or a wrong number in its error.
	for _, raw := range []string{"X-A: *gateway-value", "X-A: !!int gateway-value", "{X-A: gateway-value"} {
		t.Setenv("NIGHTAGENT_REPORT_EXTRA_HEADERS", raw)
		if _, err := loadModelSettings(t, ""); err == nil || !strings.HasPrefix(err.Error(), "report.extra_headers") || strings.Contains(err.Error(), "gateway-value") {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestModelExtrasEnvironment(t *testing.T) {
	t.Setenv("NIGHTAGENT_MODEL_LAB_EXTRA_HEADERS", `{"X-Tenant":"night-environment"}`)
	t.Setenv("NIGHTAGENT_MODEL_LAB_EXTRA_BODY", `{"seed":12345678901234567890123}`)
	t.Setenv("NIGHTAGENT_REPORT_EXTRA_HEADERS", "X-Tenant: report-environment")
	t.Setenv("NIGHTAGENT_REPORT_EXTRA_BODY", "{top_k: 1.0, seed: 1e400}")
	file := "report:\n  url: http://report.example\n  model: m\n  extra_headers: {X-Saved: saved-value-1}\n" + extraLab + "    extra_headers: {X-Saved: saved-value-2}\n    extra_body: {top_p: 1}\n"
	e := modelsAPIEngine(t, file)
	lab, _ := e.s.modelNamed("lab")
	builtin, _ := e.s.modelNamed(defaultModelID)
	if fmt.Sprint(lab.ExtraHeaders, builtin.ExtraHeaders) != "map[X-Tenant:night-environment] map[X-Tenant:report-environment]" ||
		lab.ExtraBody != "{\n  \"seed\": 12345678901234567890123\n}" || builtin.ExtraBody != "{\n  \"top_k\": 1.0,\n  \"seed\": 1e400\n}" {
		t.Fatalf("models = %+v and %+v", lab, builtin)
	}
	_, _, list, raw := modelRequest(t, e, http.MethodGet, "/api/models", "", "")
	environment := modelResponseItem(t, list["items"], "lab")["environment"].(map[string]any)
	if environment["extra_headers"] != "NIGHTAGENT_MODEL_LAB_EXTRA_HEADERS" || environment["extra_body"] != "NIGHTAGENT_MODEL_LAB_EXTRA_BODY" || strings.Contains(raw, "-environment") {
		t.Fatalf("lab = %s", raw)
	}
	environment = modelResponseItem(t, list["items"], defaultModelID)["environment"].(map[string]any)
	if environment["extra_headers"] != "NIGHTAGENT_REPORT_EXTRA_HEADERS" || environment["extra_body"] != "NIGHTAGENT_REPORT_EXTRA_BODY" {
		t.Fatalf("built-in environment = %v", environment)
	}

	// What the page sends back for a locked field changes nothing in the file.
	for id, kind := range map[string]string{"lab": "http://lab.example", defaultModelID: "http://report.example"} {
		body := `{"id":"` + id + `","kind":"openai","name":"Renamed","uses":[],"fields":{"url":"` + kind + `","extra_headers":{"X-Tenant":"` + maskedSecret + `","X-Typed":"typed-value"},"extra_body":"{\"typed\":1}"}}`
		if status, _, _, raw := modelRequest(t, e, http.MethodPut, "/api/models/"+id, body, modelTag(t, e)); status != http.StatusOK {
			t.Fatalf("%s: a save with locked fields = %d: %s", id, status, raw)
		}
	}
	if status, _, _, raw := modelRequest(t, e, http.MethodPut, "/api/settings", `{"report":{"extra_headers":{"X-Tenant":"`+maskedSecret+`"},"extra_body":"{\"typed\":1}"}}`, ""); status != http.StatusOK {
		t.Fatalf("settings with locked fields = %d: %s", status, raw)
	}
	content := settingsText(t, e.s.file)
	for _, text := range []string{"saved-value-1", "saved-value-2", "top_p"} {
		if !strings.Contains(content, text) {
			t.Errorf("the file lost %s:\n%s", text, content)
		}
	}
	if strings.Contains(content, "typed") || strings.Contains(content, "environment") {
		t.Errorf("the file has a locked value:\n%s", content)
	}

	// Their headers go only to an address from the environment.
	for id, text := range map[string]string{"lab": "NIGHTAGENT_MODEL_LAB_URL", defaultModelID: "NIGHTAGENT_REPORT_URL"} {
		for _, headers := range []string{"", `,"extra_headers":{}`, `,"extra_headers":{"X-Tenant":"typed-value"}`} {
			status, _, answer, raw := modelRequest(t, e, http.MethodPost, "/api/models/test", `{"id":"`+id+`","kind":"openai","name":"x","uses":[],"fields":{"url":"http://other.example"`+headers+`}}`, "")
			if status != http.StatusConflict || answer["code"] != "credentials_required" || !strings.Contains(raw, text) {
				t.Errorf("%s with %q at a new address = %d: %s", id, headers, status, raw)
			}
		}
		if status, _, answer, _ := modelRequest(t, e, http.MethodDelete, "/api/models/"+id, `{}`, modelTag(t, e)); status != http.StatusConflict || answer["code"] != "locked_by_environment" {
			t.Errorf("delete of %s = %d, %v", id, status, answer)
		}
	}
	if status, _, answer, _ := modelRequest(t, e, http.MethodPut, "/api/settings", `{"report":{"url":"http://other.example"}}`, ""); status != http.StatusConflict || answer["code"] != "credentials_required" {
		t.Errorf("settings at a new address = %d, %v", status, answer)
	}

	t.Setenv("NIGHTAGENT_MODEL_LAB_EXTRA_HEADERS", "")
	t.Setenv("NIGHTAGENT_MODEL_LAB_EXTRA_BODY", "")
	s, err := loadModelSettings(t, file)
	must(t, err)
	if lab, _ = s.modelNamed("lab"); len(lab.ExtraHeaders) != 0 || lab.ExtraBody != "" {
		t.Errorf("empty variables gave %+v", lab)
	}
}
