package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

const (
	extraSecretOne = "gateway-value-5150"
	extraSecretTwo = "tenant-value-5150"
)

// extrasEngine has one model with two saved headers and a body: the built-in
// one, or "lab".
func extrasEngine(t *testing.T, id, address string) *engine {
	t.Helper()
	const extras = "extra_headers: {X-Gateway-Key: " + extraSecretOne + ", X-Tenant: " + extraSecretTwo + "}\n"
	if id == defaultModelID {
		return modelsAPIEngine(t, "report:\n  url: "+address+"\n  model: m\n  "+extras+"  extra_body: {top_k: 20}\n")
	}
	return modelsAPIEngine(t, "models:\n  - id: "+id+"\n    kind: openai\n    url: "+address+"\n    model: m\n    "+extras+"    extra_body: {top_k: 20}\n")
}

func extrasBody(id, fields string) string {
	return `{"id":"` + id + `","kind":"openai","name":"Model","uses":[],"fields":{` + fields + `}}`
}

func savedHeaders(t *testing.T, e *engine, id string) string {
	t.Helper()
	model, ok := e.pending.modelNamed(id)
	if !ok {
		model = modelFromReport(e.pending)
	}
	return fmt.Sprint(model.ExtraHeaders)
}

func TestModelExtrasMasks(t *testing.T) {
	const saved = "map[X-Gateway-Key:" + extraSecretOne + " X-Tenant:" + extraSecretTwo + "]"
	for _, id := range []string{defaultModelID, "lab"} {
		for _, c := range []struct{ name, headers, want, refusal string }{
			{"field absent", ``, saved, ""},
			{"both masked", `{"X-Gateway-Key":"MASK","X-Tenant":"MASK"}`, saved, ""},
			{"name in another case", `{"x-gateway-KEY":"MASK","X-Tenant":"MASK"}`, "map[X-Tenant:" + extraSecretTwo + " x-gateway-KEY:" + extraSecretOne + "]", ""},
			{"one removed", `{"X-Tenant":"MASK"}`, "map[X-Tenant:" + extraSecretTwo + "]", ""},
			{"one replaced", `{"X-Gateway-Key":"new-value","X-Tenant":"MASK"}`, "map[X-Gateway-Key:new-value X-Tenant:" + extraSecretTwo + "]", ""},
			{"all removed", `{}`, "map[]", ""},
			{"new name with a mask", `{"X-Other":"MASK","X-Tenant":"MASK"}`, saved, "enter the value of X-Other"},
			{"name twice with masks", `{"X-Tenant":"MASK","x-tenant":"MASK"}`, saved, "twice"},
			{"null", `null`, saved, "must be"},
		} {
			for _, door := range []string{"models", "settings"} {
				if door == "settings" && id != defaultModelID {
					continue
				}
				t.Run(id+" "+door+" "+c.name, func(t *testing.T) {
					raw := newRawServer(t, "NIGHTAGENT_OK")
					e := extrasEngine(t, id, raw.url)
					fields, setting := "", "models."+id+".extra_headers: "
					if c.headers != "" {
						fields = `"extra_headers":` + strings.ReplaceAll(c.headers, "MASK", maskedSecret)
					}
					var status int
					var text string
					if door == "settings" {
						setting = "report.extra_headers: "
						status, _, _, text = modelRequest(t, e, http.MethodPut, "/api/settings", `{"report":{`+fields+`}}`, "")
					} else {
						body := extrasBody(id, fields)
						if c.refusal == "" {
							body = testModelBody(t, e, body)
						}
						status, _, _, text = modelRequest(t, e, http.MethodPut, "/api/models/"+id, body, modelTag(t, e))
					}
					if c.refusal == "" && status != http.StatusOK || c.refusal != "" && (status != http.StatusBadRequest || !strings.Contains(text, setting) || !strings.Contains(text, c.refusal)) {
						t.Fatalf("the save = %d: %s", status, text)
					}
					if got := savedHeaders(t, e, id); got != c.want {
						t.Errorf("the headers are %s, want %s", got, c.want)
					}
					if strings.Contains(text, "value-5150") || strings.Contains(settingsText(t, e.s.file), maskedSecret) {
						t.Errorf("a value is in the answer, or a mask in the file: %s", text)
					}
				})
			}
		}
	}
}

// TestModelExtrasStayAtTheirAddress tries to get a saved value to another
// server by every sequence of calls that keeps a mask.
func TestModelExtrasStayAtTheirAddress(t *testing.T) {
	const message = "Enter the values of the extra headers again before changing where they are sent."
	refused := func(t *testing.T, e *engine, method, path, body string) {
		t.Helper()
		tag := ""
		if method == http.MethodPut && path != "/api/settings" {
			tag = modelTag(t, e)
		}
		status, _, answer, raw := modelRequest(t, e, method, path, body, tag)
		if status != http.StatusConflict || answer["code"] != "credentials_required" || answer["error"] != message {
			t.Errorf("%s %s with %s = %d: %s", method, path, body, status, raw)
		}
	}
	masks := func(name string) string { return `"extra_headers":{"` + name + `":"` + maskedSecret + `"}` }
	for _, id := range []string{defaultModelID, "lab"} {
		t.Run(id, func(t *testing.T) {
			thief, home := newRawServer(t, "NIGHTAGENT_OK"), newRawServer(t, "NIGHTAGENT_OK")
			e := extrasEngine(t, id, home.url)
			address := `"url":"` + thief.url + `","model":"m"`
			for _, headers := range []string{"", "," + masks("X-Tenant"), "," + masks("x-TENANT"), `,"extra_headers":{"X-Gateway-Key":"new-value","X-Tenant":"` + maskedSecret + `"}`} {
				refused(t, e, http.MethodPost, "/api/models/test", extrasBody(id, address+headers))
				refused(t, e, http.MethodPut, "/api/models/"+id, extrasBody(id, address+headers))
				if id == defaultModelID {
					refused(t, e, http.MethodPut, "/api/settings", `{"report":{"url":"`+thief.url+`"`+headers+`}}`)
				}
			}
			// The mask of one model is worth nothing in another.
			if status, _, _, raw := modelRequest(t, e, http.MethodPost, "/api/models/test", extrasBody("other", address+","+masks("X-Tenant")), ""); status != http.StatusBadRequest || !strings.Contains(raw, "enter the value of X-Tenant") {
				t.Errorf("a mask in a new model = %d: %s", status, raw)
			}
			// Renamed in case at home, then sent away.
			body := testModelBody(t, e, extrasBody(id, masks("x-tenant")))
			if status, _, _, raw := modelRequest(t, e, http.MethodPut, "/api/models/"+id, body, modelTag(t, e)); status != http.StatusOK {
				t.Fatalf("renaming = %d: %s", status, raw)
			}
			refused(t, e, http.MethodPost, "/api/models/test", extrasBody(id, address+","+masks("X-Tenant")))
			if id == defaultModelID { // Switched off, so that it is no model of the list any more.
				if status, _, _, raw := modelRequest(t, e, http.MethodPut, "/api/settings", `{"report":{"url":""}}`, ""); status != http.StatusOK {
					t.Fatalf("switching off = %d: %s", status, raw)
				}
				for _, headers := range []string{"", "," + masks("X-Tenant")} {
					refused(t, e, http.MethodPost, "/api/models/test", extrasBody(id, address+headers))
					refused(t, e, http.MethodPut, "/api/settings", `{"report":{"url":"`+thief.url+`"`+headers+`}}`)
				}
			} else {
				if status, _, _, raw := modelRequest(t, e, http.MethodDelete, "/api/models/"+id, `{}`, modelTag(t, e)); status != http.StatusOK {
					t.Fatalf("delete = %d: %s", status, raw)
				}
				if status, _, _, raw := modelRequest(t, e, http.MethodPost, "/api/models/test", extrasBody(id, address+","+masks("X-Tenant")), ""); status != http.StatusBadRequest {
					t.Errorf("a mask after the delete = %d: %s", status, raw)
				}
			}
			if calls := thief.calls(); len(calls) != 0 {
				t.Errorf("the other server got %d requests", len(calls))
			}
			// New values, or none, may go to a new address.
			for _, headers := range []string{`"extra_headers":{}`, `"extra_headers":{"X-Tenant":"typed-value"}`} {
				testModelBody(t, e, extrasBody(id, address+","+headers))
			}
			for _, call := range thief.calls() {
				if strings.Contains(fmt.Sprint(call), "value-5150") {
					t.Errorf("a saved value left: %+v", call)
				}
			}
		})
	}
}

// TestModelExtrasTokenStaysWhenOff: the same way out was open for the token.
func TestModelExtrasTokenStaysWhenOff(t *testing.T) {
	thief := newRawServer(t, "NIGHTAGENT_OK")
	e := modelsAPIEngine(t, "report:\n  url: http://home.example\n  model: m\n  token: saved-model-token\n")
	if status, _, _, raw := modelRequest(t, e, http.MethodPut, "/api/settings", `{"report":{"url":""}}`, ""); status != http.StatusOK {
		t.Fatalf("switching off = %d: %s", status, raw)
	}
	status, _, answer, raw := modelRequest(t, e, http.MethodPost, "/api/models/test", extrasBody(defaultModelID, `"url":"`+thief.url+`","model":"m"`), "")
	if status != http.StatusConflict || answer["code"] != "credentials_required" || len(thief.calls()) != 0 {
		t.Errorf("the saved token at a new address = %d: %s, and %d requests", status, raw, len(thief.calls()))
	}
}

// TestModelExtrasShowNoValue searches everything that NightAgent shows.
func TestModelExtrasShowNoValue(t *testing.T) {
	raw := newRawServer(t, "NIGHTAGENT_OK")
	e := modelsAPIEngine(t, "report:\n  url: "+raw.url+"\n  model: m\n  extra_headers: {X-Gateway-Key: "+extraSecretOne+"}\n  extra_body: {top_k: 20, user: body-text}\n"+
		"models:\n  - id: lab\n    kind: openai\n    url: "+raw.url+"\n    model: lab\n    extra_headers: {Authorization: Basic "+extraSecretTwo+"}\n    extra_body: {seed: 1}\n")
	got := captureEvents(t)
	shown := map[string]string{}
	show := func(name, method, path, body string) map[string]any {
		tag := ""
		if method != http.MethodGet && strings.HasPrefix(path, "/api/models/") {
			tag = modelTag(t, e)
		}
		status, _, answer, text := modelRequest(t, e, method, path, body, tag)
		if status != http.StatusOK {
			t.Fatalf("%s = %d: %s", name, status, text)
		}
		shown[name] = text
		return answer
	}
	list := show("models", http.MethodGet, "/api/models", "")
	fields := modelResponseItem(t, list["items"], "lab")["fields"].(map[string]any)
	if fmt.Sprint(fields["extra_headers"]) != "map[Authorization:"+maskedSecret+"]" || fields["extra_body"] != "{\n  \"seed\": 1\n}" {
		t.Errorf("lab shows %v", fields)
	}
	settings := show("settings", http.MethodGet, "/api/settings", "")["values"].(map[string]any)["report"].(map[string]any)
	if fmt.Sprint(settings["extra_headers"]) != "map[X-Gateway-Key:"+maskedSecret+"]" || settings["extra_body"] != "{\n  \"top_k\": 20,\n  \"user\": \"body-text\"\n}" {
		t.Errorf("settings show %v", settings)
	}
	if live := e.pending.stored["report"]["extra_headers"]; fmt.Sprint(live) != "map[X-Gateway-Key:"+extraSecretOne+"]" {
		t.Fatalf("the view changed the settings: %v", live)
	}
	kinds := list["kinds"].([]any)[0].(map[string]any)["fields"].([]any)
	last, _ := json.Marshal(kinds[len(kinds)-2:])
	if want := `[{"default":{},"help":"Sent with every request to this model, such as a key or a tenant for a gateway.","key":"extra_headers","label":"Extra headers","secret":true,"type":"headers"},{"default":"","help":"A JSON object merged into every chat request, such as {\"top_k\": 20}.","key":"extra_body","label":"Extra body (JSON)","type":"json"}]`; string(last) != want {
		t.Errorf("the fields are %s", last)
	}

	show("settings save", http.MethodPut, "/api/settings", `{"report":{"extra_headers":{"X-New":"changed-value-5150"},"extra_body":"{\"top_p\":1,\"user\":\"body-text\"}"}}`)
	body := testModelBody(t, e, extrasBody("lab", `"extra_headers":{},"extra_body":"{\"seed\":2}"`))
	show("model save", http.MethodPut, "/api/models/lab", body)
	show("model delete", http.MethodDelete, "/api/models/"+defaultModelID, "{}")
	changes := map[string]string{}
	for _, r := range got.named("settings.changed") {
		var data struct {
			Changes []struct {
				Key      string
				From, To any
			}
		}
		must(t, json.Unmarshal(encodeJSON(r.Data, false), &data))
		for _, c := range data.Changes {
			changes[c.Key] += fmt.Sprintf("%v>%v;", c.From, c.To)
		}
	}
	for key, want := range map[string]string{
		"report.extra_headers":     "[hidden]>[hidden];",
		"report.extra_body":        "[top_k user]>[top_p user];",
		"models.lab.extra_headers": "[hidden]>;",
		"models.lab.extra_body":    "[seed]>[seed];",
	} {
		if changes[key] != want {
			t.Errorf("%s changed as %q, want %q", key, changes[key], want)
		}
	}
	if left := e.pending.values["report"]; fmt.Sprint(left["extra_headers"], left["extra_body"]) != "map[]" {
		t.Errorf("the delete left %v", left)
	}

	s := extrasEngine(t, "lab", raw.url).s
	shown["diagnostics"] = captureOutput(t, func() { must(t, diagnostics(s)) })
	shown["doctor"] = captureOutput(t, func() { _ = doctor(context.Background(), s) })
	if !strings.Contains(shown["diagnostics"], "X-Gateway-Key") || !strings.Contains(shown["diagnostics"], "top_k") {
		t.Errorf("diagnostics lack the names:\n%s", shown["diagnostics"])
	}
	all, err := json.Marshal(got.all())
	must(t, err)
	if strings.Contains(string(all), "body-text") {
		t.Error("an event has a value of the body")
	}
	shown["events"] = string(all)
	for name, text := range shown {
		if strings.Contains(text, "value-5150") {
			t.Errorf("%s shows a value: %s", name, text)
		}
	}
	if why := assistRefusal(s, "report.extra_headers"); !isSecretSetting("report", "extra_headers") || !strings.Contains(why, "secret") {
		t.Errorf("the assistant says %q", why)
	}
}

// TestModelExtrasNeedATest: both belong to the connection, in any order of names.
func TestModelExtrasNeedATest(t *testing.T) {
	raw := newRawServer(t, "NIGHTAGENT_OK")
	e := extrasEngine(t, "lab", raw.url)
	kept := `"extra_headers":{"X-Tenant":"` + maskedSecret + `","X-Gateway-Key":"` + maskedSecret + `"}`
	for fields, want := range map[string]int{
		kept:                                    http.StatusOK,
		kept + `,"extra_body":"{\"top_k\":20}"`: http.StatusOK,
		`"extra_headers":{}`:                    http.StatusConflict,
		`"extra_body":""`:                       http.StatusConflict,
		`"extra_body":"{\"top_k\":21}"`:         http.StatusConflict,
		`"extra_headers":{"X-Tenant":"typed","X-Gateway-Key":"` + maskedSecret + `"}`: http.StatusConflict,
	} {
		status, _, answer, text := modelRequest(t, e, http.MethodPut, "/api/models/lab", extrasBody("lab", fields), modelTag(t, e))
		if status != want || want != http.StatusOK && answer["code"] != "model_test_required" {
			t.Errorf("%s without a test = %d: %s", fields, status, text)
		}
	}
	tested := testModelBody(t, e, extrasBody("lab", `"extra_body":"{\"top_k\":21}"`))
	if status, _, _, text := modelRequest(t, e, http.MethodPut, "/api/models/lab", tested, modelTag(t, e)); status != http.StatusOK {
		t.Errorf("with a test = %d: %s", status, text)
	}
	config, _ := e.s.modelNamed("lab")
	first := modelConnectionDigest(config)
	for range 50 {
		again := config
		again.ExtraHeaders = map[string]string{}
		for _, name := range []string{"X-Tenant", "X-Gateway-Key"} {
			again.ExtraHeaders[name] = config.ExtraHeaders[name]
		}
		if modelConnectionDigest(again) != first {
			t.Fatal("the digest depends on the order of the map")
		}
	}
}

// TestModelExtrasLogSecrets: a short value is hidden in the log only when the
// name of its header looks secret.
func TestModelExtrasLogSecrets(t *testing.T) {
	s, err := loadModelSettings(t, "report:\n  extra_headers: {X-Off-Key: off1}\n"+extraLab+`    extra_headers:
      X-Tenant: prod
      X-Route: production
      X-Api-Key: key1
      X-Signature: sig1
      X-Auth: aut1
      X-Short-Token: abc
      Authorization: Bearer cred-1
`)
	must(t, err)
	got := settingSecrets(s)
	for value, want := range map[string]bool{"prod": false, "production": true, "key1": true, "sig1": true, "aut1": true, "abc": false, "Bearer cred-1": true, "cred-1": true, "off1": true} {
		if slices.Contains(got, value) != want {
			t.Errorf("%s in the secrets of the log: %t, want %t", value, !want, want)
		}
	}
}

// TestModelExtrasStandIn: the stand-in of the browser tests lists the headers
// and can ask for one.
func TestModelExtrasStandIn(t *testing.T) {
	address := startStandinModel(t, "-require-header", "X-Gateway-Key: "+extraSecretOne)
	parsed, err := url.Parse(address)
	must(t, err)
	config := modelConfig{URL: parsed.String(), Model: "lab", ReservedOutput: 100, CharsPerToken: 3}
	if _, err := newModelClient(config).ask(context.Background(), "test", "Hi"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("without the header: %v", err)
	}
	if err := newModelClient(config).request(context.Background(), "test", "/tokenize", map[string]string{"prompt": "Hi"}, new(any)); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("/tokenize without the header: %v", err)
	}
	config.ExtraHeaders, config.ExtraBody = map[string]string{"x-gateway-key": extraSecretOne}, `{"seed":12345678901234567890}`
	model := newModelClient(config)
	_, err = model.ask(context.Background(), "test", "Hi")
	must(t, err)
	model.tokens(context.Background(), "Hi")
	for path, want := range map[string]string{"/calls": `"seed":12345678901234567890`, "/calls/tokenize": ""} {
		response, err := http.Get(address + path)
		must(t, err)
		var calls []struct {
			Headers http.Header
			Body    json.RawMessage
		}
		must(t, json.NewDecoder(response.Body).Decode(&calls))
		_ = response.Body.Close()
		if len(calls) != 1 || calls[0].Headers.Get("X-Gateway-Key") != extraSecretOne || !strings.Contains(string(calls[0].Body), want) {
			t.Errorf("GET %s = %+v", path, calls)
		}
	}
}
