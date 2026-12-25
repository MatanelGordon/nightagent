package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.yaml.in/yaml/v4"
)

// The setting mcp.hooks: what NightAgent runs or calls by itself when something
// happened. A command is a list of arguments that no shell sees.

const (
	hooksMost       = 8
	hookArgsMost    = 30
	hookArgChars    = 1000
	hookTimeout     = 10 * time.Second
	hookTimeoutMost = 30 * time.Second
)

type hookConfig struct {
	ID      string   `yaml:"id" json:"id"`
	Off     bool     `yaml:"off,omitempty" json:"off,omitempty"`
	Events  []string `yaml:"events" json:"events"`
	Run     string   `yaml:"run,omitempty" json:"run,omitempty"`
	Step    string   `yaml:"step,omitempty" json:"step,omitempty"`
	Command []string `yaml:"command,omitempty" json:"command,omitempty"`
	URL     string   `yaml:"url,omitempty" json:"url,omitempty"`
	Timeout string   `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

func (h hookConfig) limit() time.Duration {
	if d, err := time.ParseDuration(h.Timeout); err == nil {
		return d
	}
	return hookTimeout
}

func (h hookConfig) kind() string {
	if h.URL != "" {
		return "webhook"
	}
	return "command"
}

func (h hookConfig) filter() feedFilter {
	return feedFilter{names: h.Events, run: h.Run, step: h.Step}
}

func (s *settings) hooks() []hookConfig { return s.values["mcp"]["hooks"].([]hookConfig) }

// hookList reads the setting from YAML, and refuses a field it does not know.
func hookList(raw []byte) ([]hookConfig, error) {
	var value any
	if err := yaml.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	if value == nil {
		return []hookConfig{}, nil
	}
	plain, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(plain))
	decoder.DisallowUnknownFields()
	hooks := []hookConfig{}
	if err = decoder.Decode(&hooks); err != nil {
		return nil, fmt.Errorf("must be a list of hooks with id, events and command or url: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	return hooks, nil
}

func validateHooks(hooks []hookConfig) error {
	if len(hooks) > hooksMost {
		return fmt.Errorf("mcp.hooks may have at most %d hooks", hooksMost)
	}
	seen := map[string]bool{}
	for i, hook := range hooks {
		if !sourceIDPattern.MatchString(hook.ID) {
			return fmt.Errorf("mcp.hooks[%d].id must match %s", i, sourceIDPattern)
		}
		if seen[hook.ID] {
			return fmt.Errorf("mcp.hooks has %s twice", hook.ID)
		}
		seen[hook.ID] = true
		if issue := hook.problem(); issue != "" {
			return fmt.Errorf("mcp.hooks: %s %s", hook.ID, issue)
		}
	}
	return nil
}

func (h hookConfig) problem() string {
	if len(h.Events) == 0 || len(h.Events) > len(feedNames) {
		return "must name its events, from " + strings.Join(feedNames, ", ")
	}
	for _, name := range h.Events {
		if !slices.Contains(feedNames, name) {
			return fmt.Sprintf("knows no event %q, only %s", name, strings.Join(feedNames, ", "))
		}
	}
	if d, err := time.ParseDuration(h.Timeout); h.Timeout != "" && (err != nil || d < time.Second || d > hookTimeoutMost) {
		return "must have a timeout from 1s to 30s"
	}
	if utf8.RuneCountInString(h.Run) > 200 || utf8.RuneCountInString(h.Step) > 400 {
		return "has a run or step that is too long"
	}
	if (len(h.Command) == 0) == (h.URL == "") {
		return "needs either a command or a url"
	}
	if h.URL != "" {
		address, err := url.Parse(h.URL)
		if err != nil || address.Host == "" || address.Scheme != "http" && address.Scheme != "https" || len(h.URL) > 2000 {
			return "must have an http or https url"
		}
		return ""
	}
	if len(h.Command) > hookArgsMost || slices.ContainsFunc(h.Command, func(arg string) bool {
		return utf8.RuneCountInString(arg) > hookArgChars || strings.ContainsRune(arg, 0)
	}) {
		return fmt.Sprintf("may have at most %d arguments of %d characters", hookArgsMost, hookArgChars)
	}
	if program := strings.TrimSpace(h.Command[0]); program == "" || strings.ContainsAny(program, "{}") {
		return "must name its program first, without { and }"
	}
	return ""
}

// publicHookURL is an address without what can be a secret in it. Many services
// put the key of a webhook into its path.
func publicHookURL(raw string) string {
	address, err := url.Parse(raw)
	if err != nil || address.Host == "" {
		return maskedSecret
	}
	if address.User == nil && address.RawQuery == "" && address.Fragment == "" && strings.Trim(address.Path, "/") == "" {
		return raw
	}
	return address.Scheme + "://" + address.Host + "/" + maskedSecret
}

func publicHooks(hooks []hookConfig) []hookConfig {
	public := slices.Clone(hooks)
	for i := range public {
		if public[i].URL != "" {
			public[i].URL = publicHookURL(public[i].URL)
		}
	}
	return public
}

// withHookURLs puts the saved address back into each hook that was sent as the
// page got it. A hidden address that belongs to no saved hook is refused.
func withHookURLs(raw any, saved []hookConfig) ([]hookConfig, error) {
	plain, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	hooks, err := hookList(plain)
	if err != nil {
		return nil, fmt.Errorf("mcp.hooks: %w", err)
	}
	for i := range hooks {
		if !strings.Contains(hooks[i].URL, maskedSecret) {
			continue
		}
		at := slices.IndexFunc(saved, func(old hookConfig) bool { return old.ID == hooks[i].ID && publicHookURL(old.URL) == hooks[i].URL })
		if at < 0 {
			return nil, fmt.Errorf("mcp.hooks: the address of %s is hidden, so write it in full", hooks[i].ID)
		}
		hooks[i].URL = saved[at].URL
	}
	return hooks, nil
}

// hookNames is the setting in the log: which hooks there are and what each does,
// but no command and no address, which can hold a secret.
func hookNames(value any) any {
	hooks, ok := value.([]hookConfig)
	if !ok {
		return value
	}
	names := make([]string, 0, len(hooks))
	for _, hook := range hooks {
		name := hook.ID + " (" + hook.kind()
		if hook.Off {
			name += ", off"
		}
		names = append(names, name+")")
	}
	return names
}

// hookCommandsChanged says whether saving these hooks would bring in a command
// that is not there yet.
func hookCommandsChanged(before, after []hookConfig) bool {
	for _, hook := range after {
		if len(hook.Command) > 0 && !slices.ContainsFunc(before, func(old hookConfig) bool { return reflect.DeepEqual(old.Command, hook.Command) }) {
			return true
		}
	}
	return false
}
