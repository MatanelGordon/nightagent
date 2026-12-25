package main

import (
	"os"
	"strings"
	"testing"
)

// TestMCPDocs: the guide names every tool, event, look, action, setting and
// placeholder, so that a new one is not forgotten there.
func TestMCPDocs(t *testing.T) {
	raw, err := os.ReadFile("docs/MCP.md")
	if err != nil {
		t.Fatal(err)
	}
	guide := string(raw)
	var words []string
	for _, tool := range mcpTools() {
		words = append(words, tool.name)
	}
	words = append(words, feedNames...)
	words = append(words, lookNames()...)
	words = append(words, planActions...)
	words = append(words, "{event}", "{run}", "{step}", "{status}", "{message}", resourceStatus)
	for key := range defaults()["mcp"] {
		words = append(words, "mcp."+key)
	}
	for _, word := range words {
		if !strings.Contains(guide, "`"+word+"`") {
			t.Errorf("docs/MCP.md does not name `%s`", word)
		}
	}
}
