package main

import "testing"

func TestJoinNoteStub(t *testing.T) {
	note, err := joinNote(testSettings(t, nil), "run", []string{"a.md", "b.md"}, map[string]string{"a.md": "a", "b.md": "b"})
	if err != nil || note != "" {
		t.Fatalf("stub returned %q, %v", note, err)
	}
}
