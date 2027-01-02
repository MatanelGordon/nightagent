package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
)

const defaultModelID = "default"

type modelUse struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

var modelUses = []modelUse{
	{Name: "report", Label: "Report generation"},
	{Name: "logs", Label: "Activity inquiry"},
	{Name: "settings", Label: "Settings assistant"},
	{Name: askUse, Label: "MCP assistant"},
}

type modelField struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Help     string   `json:"help"`
	Type     string   `json:"type"`
	Unit     string   `json:"unit,omitempty"` // what the number counts, shown beside the input
	Choices  []string `json:"choices,omitempty"`
	Default  any      `json:"default"`
	Secret   bool     `json:"secret,omitempty"`
	Required bool     `json:"required,omitempty"`
}

type modelKind struct {
	Name, Label string
	Fields      []modelField
}

var modelKinds = []modelKind{{
	Name: "openai", Label: "OpenAI-compatible endpoint",
	Fields: []modelField{
		{Key: "url", Label: "URL", Help: "Include http:// or https:// and any API base path.", Type: "url", Default: "", Required: true},
		{Key: "model", Label: "Model ID", Help: "The name the endpoint expects, such as qwen/qwen3.", Type: "text", Default: "", Required: true},
		{Key: "token", Label: "Token", Help: "Leave empty when no bearer credential is needed. A saved secret stays masked.", Type: "text", Default: "", Secret: true},
		{Key: "context_window", Label: "Context window", Help: "Tokens available to input and output together.", Type: "number", Unit: "tokens", Default: 64000},
		{Key: "reserved_output", Label: "Reserved output", Help: "Tokens held back for the response.", Type: "number", Unit: "tokens", Default: 4096},
		{Key: "reasoning_effort", Label: "Reasoning effort", Help: "Empty uses the provider default.", Type: "choice", Choices: []string{"", "none", "minimal", "low", "medium", "high", "xhigh"}, Default: ""},
		{Key: "temperature", Label: "Temperature", Help: "From 0 to 2.", Type: "decimal", Default: 0.2},
		{Key: "request_timeout", Label: "Request timeout", Help: "How long one call may take.", Type: "duration", Default: "2m"},
		{Key: "chars_per_token", Label: "Characters per token", Help: "Used to estimate prompt size before sending.", Type: "decimal", Default: 3.0},
		{Key: "extra_headers", Label: "Extra headers", Help: "Sent with every request to this model, such as a key or a tenant for a gateway.", Type: "headers", Default: map[string]string{}, Secret: true},
		{Key: "extra_body", Label: "Extra body (JSON)", Help: `A JSON object merged into every chat request, such as {"top_k": 20}.`, Type: "json", Default: ""},
	},
}}

func modelKindNamed(name string) (modelKind, bool) {
	for _, kind := range modelKinds {
		if kind.Name == name {
			return kind, true
		}
	}
	return modelKind{}, false
}

type modelConfig struct {
	ID, Kind, Name                string
	URL, Model, Token             string
	ContextWindow, ReservedOutput int
	ReasoningEffort               string
	Temperature                   float64
	RequestTimeout                time.Duration
	CharsPerToken                 float64
	ExtraHeaders                  map[string]string // secret values
	ExtraBody                     string            // the text of a JSON object, or ""
	Uses                          []string
	Builtin, usesSet              bool
}

func (s *settings) modelList() []modelConfig {
	result := make([]modelConfig, len(s.models))
	copy(result, s.models)
	for i := range result {
		result[i].Uses = slices.Clone(result[i].Uses)
	}
	return result
}

func (s *settings) modelNamed(id string) (modelConfig, bool) {
	for _, model := range s.models {
		if model.ID == id {
			model.Uses = slices.Clone(model.Uses)
			return model, true
		}
	}
	return modelConfig{}, false
}

func (s *settings) modelFor(use string) (modelConfig, bool) {
	for _, model := range s.models {
		if slices.Contains(model.Uses, use) {
			model.Uses = slices.Clone(model.Uses)
			return model, true
		}
	}
	return modelConfig{}, false
}

func modelFromReport(s *settings) modelConfig {
	return modelConfig{
		ID: defaultModelID, Kind: "openai", Name: "Default model", Builtin: true,
		URL: s.str("report", "url"), Model: s.str("report", "model"), Token: s.str("report", "token"),
		ContextWindow: s.integer("report", "context_window"), ReservedOutput: s.integer("report", "reserved_output"),
		ReasoningEffort: s.str("report", "reasoning_effort"), Temperature: s.decimal("report", "temperature"),
		RequestTimeout: s.duration("report", "request_timeout"), CharsPerToken: s.decimal("report", "chars_per_token"),
		ExtraHeaders: s.values["report"]["extra_headers"].(map[string]string), ExtraBody: s.str("report", "extra_body"),
	}
}

func (s *settings) prepareModels() error {
	parsed := make([]modelConfig, 0, len(s.storedModels)+1)
	seen := map[string]bool{}
	defaultIndex := -1
	for i, raw := range s.storedModels {
		model, err := parseModel(i, raw)
		if err != nil {
			return err
		}
		if seen[model.ID] {
			return fmt.Errorf("models.%s.id is duplicated", model.ID)
		}
		seen[model.ID] = true
		if model.ID == defaultModelID {
			defaultIndex = len(parsed)
		}
		parsed = append(parsed, model)
	}
	if defaultIndex < 0 {
		defaultIndex = len(parsed)
		parsed = append(parsed, modelConfig{ID: defaultModelID, Kind: "openai", Name: "Default model", Builtin: true})
	}
	builtin := modelFromReport(s)
	builtin.Name = parsed[defaultIndex].Name
	builtin.Uses = slices.Clone(parsed[defaultIndex].Uses)
	builtin.usesSet = parsed[defaultIndex].usesSet
	parsed[defaultIndex] = builtin
	if err := s.applyModelEnvironment(parsed); err != nil {
		return err
	}
	for _, model := range parsed {
		if model.ID == defaultModelID {
			s.setReportModel(model)
		}
	}
	s.models = parsed
	return nil
}

func (s *settings) validateModels() error {
	parsed := s.models
	defaultIndex := slices.IndexFunc(parsed, func(model modelConfig) bool { return model.ID == defaultModelID })
	for _, model := range parsed {
		for _, use := range model.Uses {
			if !slices.ContainsFunc(modelUses, func(item modelUse) bool { return item.Name == use }) {
				return fmt.Errorf("models.%s.uses contains unknown use %s", model.ID, use)
			}
		}
		if model.ID != defaultModelID {
			if err := validateModel(model); err != nil {
				return err
			}
		}
	}
	owners := map[string]string{}
	for _, model := range parsed {
		for _, use := range model.Uses {
			if from := owners[use]; from != "" {
				return fmt.Errorf("models use %s is assigned to %s and %s", use, from, model.ID)
			}
			owners[use] = model.ID
		}
	}
	if parsed[defaultIndex].URL != "" && !parsed[defaultIndex].usesSet {
		for _, use := range modelUses {
			if owners[use.Name] == "" {
				parsed[defaultIndex].Uses = append(parsed[defaultIndex].Uses, use.Name)
			}
		}
	}
	result := make([]modelConfig, 0, len(parsed))
	if parsed[defaultIndex].URL != "" {
		result = append(result, parsed[defaultIndex])
	}
	for i, model := range parsed {
		if i != defaultIndex && model.ID != defaultModelID {
			result = append(result, model)
		}
	}
	s.models = result
	return nil
}

func parseModel(index int, raw map[string]any) (modelConfig, error) {
	id, ok := raw["id"].(string)
	if !ok || !sourceIDPattern.MatchString(id) {
		return modelConfig{}, fmt.Errorf("%s must match %s", modelSettingName(index, raw, "id"), sourceIDPattern)
	}
	model := modelConfig{ID: id, Name: id, Kind: "openai"}
	allowed := map[string]bool{"id": true, "name": true, "uses": true}
	if id == defaultModelID {
		model.Name, model.Builtin = "Default model", true
		for key := range raw {
			if !allowed[key] {
				return modelConfig{}, fmt.Errorf("models.default.%s does not apply to the default model", key)
			}
		}
	} else {
		kindName, ok := raw["kind"].(string)
		if !ok || kindName == "" {
			return modelConfig{}, fmt.Errorf("models.%s.kind is required", id)
		}
		kind, found := modelKindNamed(kindName)
		if !found {
			return modelConfig{}, fmt.Errorf("models.%s.kind is unknown: %s", id, kindName)
		}
		model.Kind = kindName
		allowed["kind"] = true
		for _, field := range kind.Fields {
			allowed[field.Key] = true
		}
		for key := range raw {
			if !allowed[key] {
				return modelConfig{}, fmt.Errorf("models.%s.%s is unknown", id, key)
			}
		}
		if err := setModelFields(&model, raw, kind); err != nil {
			return modelConfig{}, err
		}
	}
	var err error
	if model.Name, err = sourceString(raw, "name", model.Name); err != nil {
		return modelConfig{}, fmt.Errorf("models.%s.name: %w", id, err)
	}
	if model.Name == "" {
		model.Name = id
		if id == defaultModelID {
			model.Name = "Default model"
		}
	}
	if value, exists := raw["uses"]; exists {
		model.usesSet = true
		if model.Uses, err = modelUseList(value); err != nil {
			return modelConfig{}, fmt.Errorf("models.%s.uses: %w", id, err)
		}
	}
	for _, use := range model.Uses {
		if !slices.ContainsFunc(modelUses, func(item modelUse) bool { return item.Name == use }) {
			return modelConfig{}, fmt.Errorf("models.%s.uses contains unknown use %s", id, use)
		}
	}
	return model, nil
}

func modelSettingName(index int, raw map[string]any, key string) string {
	if id, ok := raw["id"].(string); ok && id != "" {
		return "models." + id + "." + key
	}
	return fmt.Sprintf("models[%d].%s", index, key)
}

func setModelFields(model *modelConfig, raw map[string]any, kind modelKind) error {
	values := map[string]any{}
	for _, field := range kind.Fields {
		value, exists := raw[field.Key]
		if !exists {
			value = field.Default
		}
		converted, err := modelFieldValue(field, value)
		if err != nil {
			return fmt.Errorf("models.%s.%s: %w", model.ID, field.Key, err)
		}
		values[field.Key] = converted
	}
	model.URL = values["url"].(string)
	model.Model = values["model"].(string)
	model.Token = values["token"].(string)
	model.ContextWindow = values["context_window"].(int)
	model.ReservedOutput = values["reserved_output"].(int)
	model.ReasoningEffort = values["reasoning_effort"].(string)
	model.Temperature = values["temperature"].(float64)
	model.RequestTimeout = values["request_timeout"].(time.Duration)
	model.CharsPerToken = values["chars_per_token"].(float64)
	model.ExtraHeaders = values["extra_headers"].(map[string]string)
	model.ExtraBody = values["extra_body"].(string)
	return nil
}

func modelFieldValue(field modelField, value any) (any, error) {
	switch field.Type {
	case "text", "url", "choice":
		text, ok := value.(string)
		if !ok {
			return nil, errors.New("must be text")
		}
		if field.Type == "choice" && !slices.Contains(field.Choices, text) {
			return nil, fmt.Errorf("must be one of %s", strings.Join(field.Choices, ", "))
		}
		return text, nil
	case "number":
		number, ok := value.(int)
		if !ok {
			return nil, errors.New("must be a whole number")
		}
		return number, nil
	case "decimal":
		switch number := value.(type) {
		case float64:
			return number, nil
		case int:
			return float64(number), nil
		default:
			return nil, errors.New("must be a number")
		}
	case "duration":
		text, ok := value.(string)
		if !ok {
			return nil, errors.New("must be a duration")
		}
		return time.ParseDuration(text)
	case "headers":
		return readExtraHeaders(value)
	case "json":
		return readExtraBody(value)
	}
	return nil, fmt.Errorf("has unsupported field type %q", field.Type)
}

func modelUseList(value any) ([]string, error) {
	b, err := yaml.Marshal(value)
	if err != nil {
		return nil, err
	}
	var uses []string
	if err = yaml.Unmarshal(b, &uses); err != nil {
		return nil, errors.New("must be a list of uses")
	}
	seen := map[string]bool{}
	for _, use := range uses {
		if seen[use] {
			return nil, errors.New("must not repeat a use")
		}
		seen[use] = true
	}
	return uses, nil
}

func validateModel(model modelConfig) error {
	prefix := "models." + model.ID + "."
	parsed, err := url.Parse(model.URL)
	if err != nil || parsed.Host == "" || parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New(prefix + "url must be an HTTP(S) URL without query or fragment")
	}
	if model.Model == "" {
		return errors.New(prefix + "model is required")
	}
	switch {
	case model.ReservedOutput < 1:
		return errors.New(prefix + "reserved_output must be at least 1")
	case model.ContextWindow <= model.ReservedOutput:
		return errors.New(prefix + "context_window must be larger than reserved_output")
	case model.Temperature < 0 || model.Temperature > 2:
		return errors.New(prefix + "temperature must be from 0 to 2")
	case model.RequestTimeout <= 0:
		return errors.New(prefix + "request_timeout must be a positive duration")
	case model.CharsPerToken <= 0:
		return errors.New(prefix + "chars_per_token must be more than 0")
	case !slices.Contains([]string{"", "none", "minimal", "low", "medium", "high", "xhigh"}, model.ReasoningEffort):
		return errors.New(prefix + "reasoning_effort must be empty, none, minimal, low, medium, high or xhigh")
	}
	return nil
}

func modelEnvironmentName(id, key string) string {
	return "NIGHTAGENT_MODEL_" + strings.ToUpper(strings.ReplaceAll(id, "-", "_")) + "_" + strings.ToUpper(key)
}

func (s *settings) applyModelEnvironment(models []modelConfig) error {
	type target struct {
		index int
		key   string
	}
	targets := map[string]target{}
	for i, model := range models {
		keys := []string{"name", "uses", "url", "model", "token", "context_window", "reserved_output", "reasoning_effort", "temperature", "request_timeout", "chars_per_token", "extra_headers", "extra_body"}
		for _, key := range keys {
			name := modelEnvironmentName(model.ID, key)
			if earlier, exists := targets[name]; exists {
				return fmt.Errorf("models.%s.%s has ambiguous environment name %s with models.%s.%s", model.ID, key, name, models[earlier.index].ID, earlier.key)
			}
			targets[name] = target{i, key}
		}
	}
	s.modelEnv = map[string]string{}
	for name, target := range targets {
		model := &models[target.index]
		if model.ID == defaultModelID {
			if variable := s.env["report."+target.key]; variable != "" {
				s.modelEnv[model.ID+"."+target.key] = variable
				continue
			}
		}
		raw, exists := os.LookupEnv(name)
		if !exists {
			continue
		}
		var err error
		switch target.key {
		case "name":
			model.Name = raw
		case "uses":
			model.Uses, err = modelUseListFromEnvironment(raw)
			model.usesSet = err == nil
		case "url":
			model.URL = raw
		case "model":
			model.Model = raw
		case "token":
			model.Token = raw
		case "context_window":
			model.ContextWindow, err = strconv.Atoi(raw)
		case "reserved_output":
			model.ReservedOutput, err = strconv.Atoi(raw)
		case "reasoning_effort":
			model.ReasoningEffort = raw
		case "temperature":
			model.Temperature, err = strconv.ParseFloat(raw, 64)
		case "request_timeout":
			model.RequestTimeout, err = time.ParseDuration(raw)
		case "chars_per_token":
			model.CharsPerToken, err = strconv.ParseFloat(raw, 64)
		case "extra_headers", "extra_body":
			var value any
			if value, err = modelExtraFromEnvironment(target.key, raw); err != nil {
				break
			}
			if headers, ok := value.(map[string]string); ok {
				model.ExtraHeaders = headers
			} else {
				model.ExtraBody = value.(string)
			}
		}
		if err != nil {
			return fmt.Errorf("models.%s.%s (%s): %w", model.ID, target.key, name, err)
		}
		s.modelEnv[model.ID+"."+target.key] = name
		if model.ID == defaultModelID && target.key != "name" && target.key != "uses" {
			s.env["report."+target.key] = name
		}
	}
	var unknown []string
	for _, pair := range os.Environ() {
		name, _, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(name, "NIGHTAGENT_MODEL_") {
			if _, known := targets[name]; !known {
				unknown = append(unknown, name)
			}
		}
	}
	sort.Strings(unknown)
	s.unknownModelEnv = unknown
	return nil
}

func modelUseListFromEnvironment(raw string) ([]string, error) {
	var uses []string
	if err := yaml.Unmarshal([]byte(raw), &uses); err != nil {
		return nil, errors.New("must be a YAML list such as [report, logs]")
	}
	return modelUseList(uses)
}

func (s *settings) setReportModel(model modelConfig) {
	s.values["report"]["url"] = model.URL
	s.values["report"]["model"] = model.Model
	s.values["report"]["token"] = model.Token
	s.values["report"]["context_window"] = model.ContextWindow
	s.values["report"]["reserved_output"] = model.ReservedOutput
	s.values["report"]["reasoning_effort"] = model.ReasoningEffort
	s.values["report"]["temperature"] = model.Temperature
	s.values["report"]["request_timeout"] = model.RequestTimeout.String()
	s.values["report"]["chars_per_token"] = model.CharsPerToken
	s.values["report"]["extra_headers"] = model.ExtraHeaders
	s.values["report"]["extra_body"] = model.ExtraBody
}
