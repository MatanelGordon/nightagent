package main

import (
	"regexp"
	"strings"
	"testing"
)

func usefulDescription(t *testing.T, label, help string) {
	t.Helper()
	if help == "" {
		return
	}
	if strings.HasPrefix(strings.ToLower(help), "configure ") {
		t.Fatalf("%s help starts with Configure: %q", label, help)
	}
	words := regexp.MustCompile(`[a-z0-9]+`).FindAllString(strings.ToLower(label), -1)
	if len(words) == 0 {
		return
	}
	repeated := regexp.MustCompile(`\b` + strings.Join(words, `\s+`) + `\b`)
	if repeated.MatchString(strings.ToLower(help)) {
		t.Fatalf("%s help repeats its label: %q", label, help)
	}
}

func TestSourceHelp(t *testing.T) {
	for _, name := range []string{"folder", "s3", "sftp"} {
		kind, ok := sourceKindNamed(name)
		if !ok {
			t.Fatalf("source kind %s is not registered", name)
		}
		for _, field := range kind.Fields {
			usefulDescription(t, field.Label, field.Help)
		}
	}
}

func TestModelHelp(t *testing.T) {
	for _, kind := range modelKinds {
		for _, field := range kind.Fields {
			usefulDescription(t, field.Label, field.Help)
			switch field.Key {
			case "model":
				if field.Help != "The name the endpoint expects, such as qwen/qwen3." {
					t.Errorf("model help = %q", field.Help)
				}
			case "temperature":
				if field.Help != "From 0 to 2." {
					t.Errorf("temperature help = %q", field.Help)
				}
			}
		}
	}
}

func withSources(t *testing.T, s *settings, items ...source) *engine {
	t.Helper()
	e := idleEngine(t, s)
	current := e.currentSources()
	next := &sourceSet{list: append([]source(nil), current.list...), byID: map[string]source{}}
	for id, item := range current.byID {
		next.byID[id] = item
	}
	for _, item := range items {
		id := item.Config().ID
		if earlier := next.byID[id]; earlier != nil {
			for i := range next.list {
				if next.list[i].Config().ID == id {
					next.list[i] = item
				}
			}
		} else {
			next.list = append(next.list, item)
		}
		next.byID[id] = item
	}
	e.sources.Store(next)
	return e
}
