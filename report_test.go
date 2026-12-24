package main

import (
	"bytes"
	"html/template"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReportTemplateIsDarkOfflineAndComplete(t *testing.T) {
	parsed, err := template.ParseFiles(filepath.Join("templates", "report.html"))
	must(t, err)
	started := time.Date(2026, 12, 21, 22, 39, 0, 0, time.UTC)
	finished := started.Add(4*time.Minute + 12*time.Second)
	cost := 0.125
	data := reportData{
		Run: "2026-12-21_2239",
		Step: step{
			Name: "1b-refactor.md", Slug: "1b-refactor", Status: "failed",
			Attempts: 2, Waits: 1, Started: started, Finished: finished,
			Branch: "night/legacy", Harness: "codex", Session: "session-123",
		},
		Summary: summary{
			Title: "Split the budget module", TLDR: "The refactor is mostly complete.",
			Decisions:      []decision{{What: "Inject the clock", Why: "Tests can control time."}},
			NeedsAttention: []string{"The type check fails."},
			LeftUndone:     []string{"Restore the public exports."},
			Notes:          "Check <script>alert(1)</script> against the log.",
		},
		Timeline:     []span{{Label: "Working · 4m12s", Class: "work", Width: 75}, {Label: "Waiting for budget · 1m", Class: "wait", Width: 25}},
		Model:        "qwen3.8-27b",
		Calls:        2,
		Raw:          "../../results/2026-12-21_2239/1b-refactor.md",
		Detail:       "/night/#step/2026-12-21_2239/1b-refactor.md",
		Rerun:        "/night/#step/2026-12-21_2239/1b-refactor.md/rerun",
		Patch:        "../../results/2026-12-21_2239/1b-refactor.diff",
		Font:         template.CSS("@font-face{font-family:Inter;src:url(data:font/woff2;base64,AA==)}"),
		PullRequests: []string{"https://github.com/example/nightagent/pull/42"},
		Usage:        modelUsage{PromptTokens: 120, CompletionTokens: 30, Cost: &cost},
	}
	var output bytes.Buffer
	must(t, parsed.Execute(&output, data))
	html := output.String()

	for _, want := range []string{
		"color-scheme:dark", "--ink-950:#090b18", "@media(max-width:619px)",
		`<svg class="mark-icon" viewBox="0 0 24 24"`,
		"Split the budget module", "The refactor is mostly complete.",
		"Inject the clock", "Tests can control time.", "The type check fails.",
		"Restore the public exports.", "Check &lt;script&gt;alert(1)&lt;/script&gt; against the log.",
		"2026-12-21_2239", "1b-refactor.md", "failed", "2 attempts", "1 budget wait",
		"21 Dec · 22:39 UTC", "21 Dec · 22:43 UTC", "night/legacy", "codex", "session-123",
		"Working · 4m12s", "Waiting for budget · 1m", "qwen3.8-27b", "2 model calls",
		"120 input tokens / 30 output tokens", "USD 0.12500000",
		`href="../../results/2026-12-21_2239/1b-refactor.md"`,
		`href="/night/#step/2026-12-21_2239/1b-refactor.md"`,
		`href="/night/#step/2026-12-21_2239/1b-refactor.md/rerun"`,
		`href="../../results/2026-12-21_2239/1b-refactor.diff"`,
		`href="https://github.com/example/nightagent/pull/42"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("report is missing %q", want)
		}
	}
	for _, forbidden := range []string{"<script", "<link", "@import", `src="http`, "url(http", "☾"} {
		if strings.Contains(html, forbidden) {
			t.Errorf("report can make an outside request through %q", forbidden)
		}
	}
	if strings.Contains(html, "<script>alert(1)</script>") {
		t.Error("report summary was not HTML-escaped")
	}
}
