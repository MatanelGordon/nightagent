package main

import (
	"slices"
	"strings"
	"testing"
)

// chatTestPromptEvents reads the lines between EVENTS and EXAMPLES of a
// prompt and expands "area: a b" to area.a and area.b. The line that explains
// how to read the rest has spaces before its colon, so it is not an area.
func chatTestPromptEvents(t *testing.T, prompt string) (names, lines []string) {
	t.Helper()
	_, rest, ok := strings.Cut(prompt, "\nEVENTS\n")
	if !ok {
		t.Fatalf("the prompt has no EVENTS section:\n%s", prompt)
	}
	section, _, ok := strings.Cut(rest, "\nEXAMPLES\n")
	if !ok {
		t.Fatalf("the prompt has no EXAMPLES section:\n%s", prompt)
	}
	for _, line := range strings.Split(strings.TrimSpace(section), "\n") {
		area, list, found := strings.Cut(line, ": ")
		if !found || strings.Contains(area, " ") {
			continue
		}
		lines = append(lines, area)
		for _, name := range strings.Fields(list) {
			names = append(names, area+"."+name)
		}
	}
	return names, lines
}

// chatTestCheckEvents wants the events of the prompt to be the registered
// events that are not retired: all of them, each once.
func chatTestCheckEvents(t *testing.T, kind, prompt string) {
	t.Helper()
	got, _ := chatTestPromptEvents(t, prompt)
	want := map[string]bool{}
	for _, d := range append(append([]*eventDef{}, eventList...), sessionEvents...) {
		if !d.Retired {
			want[d.Name] = true
		}
	}
	seen := map[string]bool{}
	for _, name := range got {
		switch {
		case seen[name]:
			t.Errorf("%s: the event %s is in the prompt twice", kind, name)
		case !want[name]:
			t.Errorf("%s: the prompt has %s, which is not a registered event or is retired", kind, name)
		}
		seen[name] = true
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("%s: the event %s is not in the prompt", kind, name)
		}
	}
}

// TestLogChatEvents: every area has one line, and the list explains itself,
// because a template of the operator can be older than this form of the list.
func TestLogChatEvents(t *testing.T) {
	list := logChatEvents()
	first, _, _ := strings.Cut(list, "\n")
	names, lines := chatTestPromptEvents(t, "\nEVENTS\n"+list+"\nEXAMPLES\n")
	// The name in the example has to be one that the list gives.
	_, example, _ := strings.Cut(first, "event = '")
	example, _, _ = strings.Cut(example, "'")
	if !strings.Contains(first, "An event is area.name") || !slices.Contains(names, example) {
		t.Errorf("the list starts with %q, want a line that says how to read it, with an event of the list", first)
	}
	seen := map[string]bool{}
	for _, area := range lines {
		if seen[area] {
			t.Errorf("the area %s has more than one line", area)
		}
		seen[area] = true
	}
	if !seen["step"] || !seen["session"] {
		t.Errorf("the areas are %v, want step and session among them", lines)
	}
}
