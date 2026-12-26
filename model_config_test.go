package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func loadModelSettings(t *testing.T, text string) (*settings, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return loadSettings(file)
}

func TestModelConfigCompatibility(t *testing.T) {
	t.Run("old file", func(t *testing.T) {
		s, err := loadModelSettings(t, `report:
  url: http://old-model.example/v1
  model: old-model
  token: old-model-token
  context_window: 24000
  reserved_output: 3000
  reasoning_effort: low
  temperature: 0.4
  request_timeout: 45s
  chars_per_token: 2.5
`)
		must(t, err)
		for _, use := range []string{"report", "logs", "settings", "mcp"} {
			model, ok := s.modelFor(use)
			if !ok || model.ID != defaultModelID || model.Name != "Default model" || model.URL != "http://old-model.example/v1" || model.Model != "old-model" || model.Token != "old-model-token" || model.ContextWindow != 24000 || model.ReservedOutput != 3000 || model.ReasoningEffort != "low" || model.Temperature != 0.4 || model.RequestTimeout != 45*time.Second || model.CharsPerToken != 2.5 {
				t.Fatalf("%s model = %+v, %t", use, model, ok)
			}
		}
		if len(s.storedModels) != 0 || len(s.modelList()) != 1 {
			t.Fatalf("stored models = %v, effective = %+v", s.storedModels, s.modelList())
		}
	})

	t.Run("old environment", func(t *testing.T) {
		t.Setenv("VLLM_URL", "http://environment-model.example")
		t.Setenv("VLLM_MODEL", "environment-model")
		t.Setenv("VLLM_TOKEN", "environment-model-token")
		s, err := loadModelSettings(t, `report:
  url: http://saved-model.example
  model: saved-model
  token: saved-model-token
`)
		must(t, err)
		model, ok := s.modelFor("report")
		if !ok || model.URL != "http://environment-model.example" || model.Model != "environment-model" || model.Token != "environment-model-token" {
			t.Fatalf("environment model = %+v, %t", model, ok)
		}
		for key, variable := range map[string]string{"url": "VLLM_URL", "model": "VLLM_MODEL", "token": "VLLM_TOKEN"} {
			if s.modelEnv[defaultModelID+"."+key] != variable {
				t.Errorf("%s environment = %q", key, s.modelEnv[defaultModelID+"."+key])
			}
		}
	})

	t.Run("built in hidden without URL", func(t *testing.T) {
		s, err := loadModelSettings(t, "models:\n  - id: default\n    name: Dormant\n")
		must(t, err)
		if len(s.modelList()) != 0 {
			t.Fatalf("models = %+v", s.modelList())
		}
		if _, ok := s.modelFor("report"); ok {
			t.Fatal("report model exists without a URL")
		}
	})

	t.Run("built in default name", func(t *testing.T) {
		s, err := loadModelSettings(t, "report:\n  url: http://model.example\n  model: built-in\nmodels:\n  - id: default\n    name: ''\n")
		must(t, err)
		model, ok := s.modelNamed(defaultModelID)
		if !ok || model.Name != "Default model" {
			t.Fatalf("built-in model = %+v, %t", model, ok)
		}
	})

	t.Run("explicit empty built in uses", func(t *testing.T) {
		s, err := loadModelSettings(t, "report:\n  url: http://model.example\n  model: built-in\nmodels:\n  - id: default\n    uses: []\n")
		must(t, err)
		for _, use := range []string{"report", "logs", "settings", "mcp"} {
			if _, ok := s.modelFor(use); ok {
				t.Errorf("%s was assigned", use)
			}
		}
	})
}

func TestReportModelUsesSelectedConfig(t *testing.T) {
	s, err := loadModelSettings(t, `models:
  - id: selected
    kind: openai
    url: http://model.example
    model: selected
    context_window: 12000
    reserved_output: 1200
    request_timeout: 45s
    chars_per_token: 2.5
    uses: [report]
`)
	must(t, err)
	model := newReportModel(s)
	if model.config.Model != "selected" || model.s == s || model.s.integer("report", "context_window") != 12000 || model.s.integer("report", "reserved_output") != 1200 || model.s.decimal("report", "chars_per_token") != 2.5 || model.client.Timeout != 45*time.Second {
		t.Fatalf("report settings = %+v", model.s.values["report"])
	}
	model.client.CloseIdleConnections()
}

func TestModelConfigValidation(t *testing.T) {
	cases := []struct {
		name, text, part string
	}{
		{"shape", "models: wrong\n", "models must be a list"},
		{"item shape", "models: [wrong]\n", "models[0] must be a mapping"},
		{"bad ID", "models:\n  - id: Bad\n    kind: openai\n", "models.Bad.id"},
		{"duplicate ID", "models:\n  - id: one\n    kind: openai\n    url: http://one.example\n    model: one\n  - id: one\n    kind: openai\n    url: http://two.example\n    model: two\n", "models.one.id is duplicated"},
		{"missing kind", "models:\n  - id: one\n    url: http://one.example\n    model: one\n", "models.one.kind is required"},
		{"unknown kind", "models:\n  - id: one\n    kind: missing\n", "models.one.kind is unknown"},
		{"unknown field", "models:\n  - id: one\n    kind: openai\n    url: http://one.example\n    model: one\n    extra: true\n", "models.one.extra is unknown"},
		{"built in field", "models:\n  - id: default\n    url: http://other.example\n", "models.default.url does not apply"},
		{"duplicate use", "report:\n  url: http://default.example\n  model: default\nmodels:\n  - id: default\n    uses: [logs]\n  - id: one\n    kind: openai\n    url: http://one.example\n    model: one\n    uses: [logs]\n", "models use logs is assigned to default and one"},
		{"unknown use", "models:\n  - id: one\n    kind: openai\n    url: http://one.example\n    model: one\n    uses: [planning]\n", "models.one.uses contains unknown use planning"},
		{"URL", "models:\n  - id: one\n    kind: openai\n    url: file:///tmp/model\n    model: one\n", "models.one.url must be an HTTP(S) URL"},
		{"model required", "models:\n  - id: one\n    kind: openai\n    url: http://one.example\n", "models.one.model is required"},
		{"window", "models:\n  - id: one\n    kind: openai\n    url: http://one.example\n    model: one\n    context_window: 100\n    reserved_output: 100\n", "models.one.context_window must be larger"},
		{"temperature", "models:\n  - id: one\n    kind: openai\n    url: http://one.example\n    model: one\n    temperature: 3\n", "models.one.temperature must be from 0 to 2"},
		{"duration", "models:\n  - id: one\n    kind: openai\n    url: http://one.example\n    model: one\n    request_timeout: 0s\n", "models.one.request_timeout must be a positive duration"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := loadModelSettings(t, test.text)
			if err == nil || !strings.Contains(err.Error(), test.part) {
				t.Fatalf("error = %v, want %q", err, test.part)
			}
		})
	}
}

func TestModelConfigEnvironment(t *testing.T) {
	t.Setenv("NIGHTAGENT_MODEL_NIGHT_QWEN_URL", "http://environment.example/v1")
	t.Setenv("NIGHTAGENT_MODEL_NIGHT_QWEN_TOKEN", "environment-model-token")
	t.Setenv("NIGHTAGENT_MODEL_NIGHT_QWEN_CONTEXT_WINDOW", "32000")
	t.Setenv("NIGHTAGENT_MODEL_NIGHT_QWEN_TEMPERATURE", "0.7")
	t.Setenv("NIGHTAGENT_MODEL_NIGHT_QWEN_REQUEST_TIMEOUT", "35s")
	t.Setenv("NIGHTAGENT_MODEL_NIGHT_QWEN_USES", "[logs]")
	s, err := loadModelSettings(t, `models:
  - id: night-qwen
    kind: openai
    name: Night Qwen
    url: http://saved.example
    model: qwen/qwen3
    token: saved-model-token
    context_window: 64000
    uses: [report]
`)
	must(t, err)
	model, ok := s.modelFor("logs")
	if !ok || model.ID != "night-qwen" || model.URL != "http://environment.example/v1" || model.Token != "environment-model-token" || model.ContextWindow != 32000 || model.Temperature != 0.7 || model.RequestTimeout != 35*time.Second || !slices.Equal(model.Uses, []string{"logs"}) {
		t.Fatalf("environment model = %+v, %t", model, ok)
	}
	if _, ok = s.modelFor("report"); ok {
		t.Fatal("the environment did not move the use")
	}
	for _, field := range []string{"url", "token", "context_window", "temperature", "request_timeout", "uses"} {
		if s.modelEnv["night-qwen."+field] == "" {
			t.Errorf("%s is not locked", field)
		}
	}

	t.Setenv("NIGHTAGENT_MODEL_MISSING_TOKEN", "unknown-model-token")
	other, err := loadModelSettings(t, "")
	must(t, err)
	if !slices.Contains(other.unknownModelEnv, "NIGHTAGENT_MODEL_MISSING_TOKEN") {
		t.Fatalf("unknown model environment = %v", other.unknownModelEnv)
	}
	if err = validateSourceEnvironment(other); err == nil || !strings.Contains(err.Error(), "NIGHTAGENT_MODEL_MISSING_TOKEN") {
		t.Fatalf("model environment validation = %v", err)
	}
}

func TestModelTokenMasking(t *testing.T) {
	const customToken = "custom-model-token-7331"
	s, err := loadModelSettings(t, `report:
  url: http://default.example
  model: default
  token: default-model-token-6331
models:
  - id: custom
    kind: openai
    url: http://custom.example
    model: custom
    token: `+customToken+`
    uses: [report]
`)
	must(t, err)
	if !slices.Contains(settingSecrets(s), customToken) {
		t.Fatalf("model token is absent from setting secrets: %v", settingSecrets(s))
	}
	hiddenText := newScrubber(settingSecrets(s)).text("tokens: " + customToken + " and default-model-token-6331")
	if strings.Contains(hiddenText, customToken) || strings.Contains(hiddenText, "default-model-token-6331") || strings.Count(hiddenText, hidden) != 2 {
		t.Fatalf("scrubbed text = %q", hiddenText)
	}
	diagnostics := diagnosticModels(s)
	if encoded := string(mustJSON(t, diagnostics)); strings.Contains(encoded, `"token"`) || strings.Contains(encoded, customToken) {
		t.Fatalf("diagnostics leak a token: %s", encoded)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	b, err := json.Marshal(value)
	must(t, err)
	return b
}
