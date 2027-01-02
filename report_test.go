package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReportStatusOverridesHarnessWarning(t *testing.T) {
	// Without a templates folder, so the report also shows that its four built-in files are used.
	s := templateTestSettings(t, func(c config) { c["schedule"]["timezone"] = "Europe/Paris" })
	runID, name := "2026-12-21_2239", "1a-work.md"
	root := filepath.Join(s.folder("results"), runID)
	must(t, os.MkdirAll(filepath.Join(root, ".state"), 0750))
	must(t, os.MkdirAll(filepath.Join(s.folder("responses"), runID), 0750))
	write(t, filepath.Join(root, outputName(name, ".md")), "The work is complete.")
	const warning = `[claude-code:unrecognized_model] {"model":"qwen/qwen3.8-27b"}`
	longText, err := json.Marshal(strings.Repeat("Latest attempt completed verified work. ", 400))
	must(t, err)
	log := strings.Join([]string{
		"[NightAgent] attempt at 2026-12-21T22:39:00Z (resuming: false)",
		"[stderr] " + warning,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Earlier attempt stopped after the warning."}]}}`,
		"[NightAgent] attempt at 2026-12-21T22:40:00Z (resuming: true)",
		`{"type":"assistant","message":{"content":[{"type":"text","text":` + string(longText) + `}]}}`,
	}, "\n")
	write(t, filepath.Join(root, ".state", name+".log"), log)

	started := time.Date(2026, 12, 21, 22, 39, 0, 0, time.UTC)
	p := step{Name: name, Slug: "work", Status: "done", Attempts: 2, Waits: 1, Started: started, Finished: started.Add(72 * time.Second)}
	model := newReportModel(s)
	var questions []string
	seenPrompt := map[string]bool{}
	model.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		var payload struct {
			Prompt   string
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			return nil, err
		}
		response := httptest.NewRecorder()
		switch req.URL.Path {
		case "/tokenize":
			respond(response, map[string]int{"count": (len(payload.Prompt) + 2) / 3})
		case "/v1/chat/completions":
			question := payload.Messages[0].Content
			questions = append(questions, question)
			answer := "The latest attempt completed the work."
			switch {
			case strings.Contains(question, "Return only a JSON object"):
				seenPrompt["final"] = true
				encoded, err := json.Marshal(summary{Title: "Model error: " + warning, TLDR: "The step finished successfully.", Decisions: []decision{}, NeedsAttention: []string{"Model error: " + warning}, LeftUndone: []string{}, Notes: ""})
				if err != nil {
					t.Fatal(err)
				}
				answer = string(encoded)
			case strings.Contains(question, "Summarize this session excerpt"):
				seenPrompt["map"] = true
				answer = strings.Repeat("Mapped detail from the session. ", 400)
			case strings.Contains(question, "Merge these notes"):
				seenPrompt["reduce"] = true
				answer = "Reduced authoritative notes."
			}
			respond(response, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}}}})
		default:
			t.Fatalf("unexpected model endpoint %s", req.URL.Path)
		}
		return response.Result(), nil
	})

	if _, err = makeReport(context.Background(), s, job{runID, name}, p, model); err != nil {
		t.Fatal(err)
	}
	if len(questions) < 2 {
		t.Fatalf("long report used only %d model prompt", len(questions))
	}
	if !seenPrompt["map"] || !seenPrompt["reduce"] || !seenPrompt["final"] {
		t.Fatalf("long report prompts: %v", seenPrompt)
	}
	for i, question := range questions {
		if !strings.HasPrefix(question, "[NightAgent authoritative status]\n") || !strings.Contains(question, "Step status: done\nAttempts: 2\nWaits: 1\n") || !strings.Contains(question, "This status is authoritative.") || !strings.Contains(question, "output of earlier attempts are context, not the outcome") {
			t.Errorf("model prompt %d does not begin with authoritative status:\n%s", i+1, question[:min(len(question), 600)])
		}
	}
	if !strings.Contains(strings.Join(questions, "\n"), "[Earlier attempt 1] [stderr] "+warning) {
		t.Fatal("earlier-attempt stderr was not labelled in the model input")
	}
	if !strings.Contains(strings.Join(questions, "\n"), "[Earlier attempt 1] Earlier attempt stopped after the warning.") {
		t.Fatal("earlier-attempt output was not labelled in the model input")
	}
	rendered, err := os.ReadFile(filepath.Join(s.folder("responses"), runID, outputName(name, ".html")))
	must(t, err)
	html := string(rendered)
	if strings.Contains(html, "Needs review") || strings.Contains(html, "Model error") || !strings.Contains(html, `<h1 class="mono">1a-work.md</h1>`) || !strings.Contains(html, "The work is complete.") || !strings.Contains(html, "Completed work") || !strings.Contains(html, "The step finished successfully.") || !strings.Contains(html, ">done<") || !strings.Contains(html, "1 m 12 s") {
		t.Fatalf("done report was flagged or lost its facts: %s", html)
	}
	for _, want := range []string{"23:40:12 GMT&#43;1", "21 Dec · 23:39 GMT&#43;1", "21 Dec · 23:40 GMT&#43;1"} {
		if !strings.Contains(html, want) {
			t.Errorf("report is missing local time %q", want)
		}
	}
	e := idleEngine(t, s)
	r := &run{ID: runID, Started: p.Started, Finished: p.Finished, Steps: []*step{&p}}
	e.updateIndex(r)
	index := string(mustRead(t, e.indexPath(r)))
	if !strings.Contains(index, "23:39 GMT&#43;1") || !strings.Contains(index, "23:40 GMT&#43;1") {
		t.Errorf("run summary is missing local times: %s", index)
	}
	if p.Started.Location() != time.UTC || r.Started.Location() != time.UTC {
		t.Fatal("rendering changed stored timestamps")
	}

	kept := reportSummary("done", summary{NeedsAttention: []string{"Model error: " + warning, "Approve the release.", "Check the migration output."}}, []string{warning})
	if strings.Join(kept.NeedsAttention, "|") != "Approve the release.|Check the migration output." {
		t.Fatalf("real human follow-up was removed: %v", kept.NeedsAttention)
	}
	failed := reportSummary("failed", summary{NeedsAttention: []string{"Model error: " + warning}}, []string{warning})
	if len(failed.NeedsAttention) != 1 {
		t.Fatal("failed step lost its failure")
	}
}

func TestReportPromptSaysWhatADecisionIs(t *testing.T) {
	const sentence = " In decisions, list only a choice that the session itself made between alternatives, or that a person approved, with its reason; never the status, this instruction or that the work was finished. Use an empty list for a direct answer."
	prompt, err := os.ReadFile("templates/final.txt")
	must(t, err)
	if strings.Count(string(prompt), sentence) != 1 {
		t.Fatalf("final.txt does not say once what a decision is:\n%s", prompt)
	}

	// An install with the final.txt from before this sentence is updated without a question.
	guide, err := os.ReadFile("docs/MIGRATION.md")
	must(t, err)
	_, step, found := strings.Cut(string(guide), "### 9. Update the report templates")
	if !found {
		t.Fatal("migration guide has no step 9 heading")
	}
	prefix, work, _ := migrationTemplateFixture(t)
	installed := filepath.Join(prefix, "config", "templates", "final.txt")
	write(t, installed, strings.Replace(string(prompt), sentence, "", 1))
	write(t, filepath.Join(work, "release", "templates", "final.txt"), string(prompt))
	runMigrationShell(t, migrationHeredoc(t, step, "<<'ROOT'", "ROOT"), prefix, work, nil)
	updated, err := os.ReadFile(installed)
	must(t, err)
	if string(updated) != string(prompt) {
		t.Fatalf("the earlier final.txt was not updated:\n%s", updated)
	}
	if _, err = os.Stat(installed + ".new"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the earlier final.txt was taken for an edited one: %v", err)
	}
}

func TestReportDoneAttentionPreservesActionableStderr(t *testing.T) {
	const approval = "Approval required before production deployment"
	const migration = "Warning: run the database migration manually before restart"
	const deploy = "[deploy] Apply the release after the database is ready"
	data := summary{Title: approval, NeedsAttention: []string{approval, migration, deploy}}
	got := reportSummary("done", data, []string{approval, migration, deploy})
	if got.Title != approval || !same(got.NeedsAttention, data.NeedsAttention) {
		t.Fatalf("actionable stderr was removed: title %q, attention %v", got.Title, got.NeedsAttention)
	}
	got = reportSummary("done", summary{Title: migration}, []string{migration})
	if got.Title != "Completed work" || !same(got.NeedsAttention, []string{migration}) {
		t.Fatalf("warning title was lost: title %q, attention %v", got.Title, got.NeedsAttention)
	}
	const noise = "Warning: npm WARN deprecated old-package"
	got = reportSummary("done", summary{Title: noise}, []string{noise})
	if got.Title != "Completed work" || len(got.NeedsAttention) != 0 {
		t.Fatalf("known warning noise became follow-up: title %q, attention %v", got.Title, got.NeedsAttention)
	}
}

func TestReportDoneAttentionSuppressesHarnessDiagnostics(t *testing.T) {
	const tagged = `[claude-code:unrecognized_model] {"model":"qwen/qwen3.8-27b"}`
	warnings := []string{tagged, "[codex:notice]", "npm WARN deprecated old-package", "DeprecationWarning: old API", "deprecated: old flag", "Warning: fallback was used", "[deploy]"}
	data := summary{Title: tagged, NeedsAttention: append([]string(nil), warnings...)}
	got := reportSummary("done", data, warnings)
	if got.Title != "Completed work" || !same(got.NeedsAttention, []string{"Warning: fallback was used", "[deploy]"}) {
		t.Fatalf("diagnostic suppression = title %q, attention %v", got.Title, got.NeedsAttention)
	}
	for _, title := range []string{"Model error: npm WARN deprecated old-package", "Needs review: Warning: fallback was used"} {
		got = reportSummary("done", summary{Title: title, NeedsAttention: []string{"Warning: fallback was used"}}, warnings)
		if got.Title != "Completed work" || !same(got.NeedsAttention, []string{"Warning: fallback was used"}) {
			t.Errorf("done title %q was not corrected without dropping its action: %+v", title, got)
		}
	}
}

func TestReportWordsFollowTheGlossary(t *testing.T) {
	for status, want := range map[string]string{"waiting_for_budget": "Usage-limit wait", "moved": "Went on in the queue", "": "Report"} {
		if got := statusHeadline(status); got != want {
			t.Errorf("headline of %q = %q, want %q", status, got, want)
		}
	}
	start := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	p := step{Started: start, Finished: start.Add(time.Minute), Events: []event{{At: start, Status: "waiting_for_budget"}, {At: start.Add(time.Minute), Status: "done"}}}
	if got := timeline(p); len(got) != 1 || got[0].Label != "Usage-limit wait · 1 m" {
		t.Errorf("timeline = %+v", got)
	}
}

// The wait for a silent output folder is no work, although the step is running
// all the time.
func TestReportShowsFolderWait(t *testing.T) {
	start := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	p := step{Started: start, Finished: at(20), Events: []event{
		{At: start, Status: "running"},
		{At: at(1), Status: "running", Note: folderWaitNote},
		{At: at(15), Status: "running", Note: "The output folder answers again"},
		{At: at(20), Status: "done"},
	}}
	want := []span{{"Working · 1 m", "work", 5}, {"Waiting for the folder · 14 m", "wait", 70}, {"Working · 5 m", "work", 25}}
	got := timeline(p)
	if !slices.Equal(got, want) {
		t.Errorf("timeline\n got: %+v\nwant: %+v", got, want)
	}
	template, err := readReportTemplate("templates/report.html")
	must(t, err)
	for _, test := range []struct {
		name  string
		spans []span
		want  bool
	}{{"with a wait", got, true}, {"without one", got[:1], false}} {
		var page bytes.Buffer
		must(t, template.Execute(&page, reportData{Step: p, Timeline: test.spans}))
		if has := strings.Contains(page.String(), `<span class="budget">Waiting for the folder</span>`); has != test.want {
			t.Errorf("%s: the legend names it: %v", test.name, has)
		}
	}
}

func TestReportDurationRequiresBothTimes(t *testing.T) {
	finished := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	p := &step{Name: "1a-work.md", Slug: "work", Chain: "a", Status: "not_started", Finished: finished}
	if got := timeline(*p); len(got) != 0 {
		t.Fatalf("timeline without a start = %v", got)
	}
	var overview bytes.Buffer
	if err := indexTemplate.Execute(&overview, &run{ID: "night", Steps: []*step{p}}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(overview.String(), "usage-limit waits ·") {
		t.Fatalf("overview shows a duration without a start:\n%s", overview.String())
	}
	template, err := readReportTemplate("templates/report.html")
	must(t, err)
	var report bytes.Buffer
	err = template.Execute(&report, reportData{Run: "night", Step: *p, Summary: summary{Title: "Not started", TLDR: "No work began."}})
	must(t, err)
	if strings.Contains(report.String(), " elapsed") {
		t.Fatalf("report shows a duration without a start:\n%s", report.String())
	}
}

func TestStatusLabel(t *testing.T) {
	cases := []struct{ status, want string }{
		{"waiting_for_budget", "usage-limit wait"},
		{"needs_attention", "needs attention"},
		{"done", "done"},
	}
	for _, c := range cases {
		if got := statusLabel(c.status); got != c.want {
			t.Errorf("statusLabel(%q) = %q, want %q", c.status, got, c.want)
		}
	}
}

func TestHumanDuration(t *testing.T) {
	var cases struct {
		Durations []struct {
			MS   int64
			Want string
		}
		Costs []struct {
			USD  float64
			Want string
		}
	}
	data, err := os.ReadFile("testdata/display-format.json")
	must(t, err)
	must(t, json.Unmarshal(data, &cases))
	for _, test := range cases.Durations {
		if got := humanDuration(time.Duration(test.MS) * time.Millisecond); got != test.Want {
			t.Errorf("duration %d: got %q, want %q", test.MS, got, test.Want)
		}
	}
	for _, test := range cases.Costs {
		if got := (modelUsage{Cost: &test.USD}).CostLabel(); got != test.Want {
			t.Errorf("cost %g: got %q, want %q", test.USD, got, test.Want)
		}
	}
}

func TestReportSessionStreamsAndKeepsLatestAttemptText(t *testing.T) {
	const repeated = "The shared conclusion belongs to the latest attempt."
	line := `{"type":"assistant","message":{"content":[{"type":"text","text":"` + repeated + `"}]}}`
	const final = "The final result must not be repeated."
	finalLine := `{"type":"assistant","message":{"content":[{"type":"text","text":"` + final + `"}]}}`
	log := strings.Join([]string{
		"[NightAgent] attempt at 2026-12-21T22:39:00Z (resuming: false)",
		line,
		line,
		finalLine,
		"[stderr] transient warning",
		"[stderr] transient warning",
		"[NightAgent] attempt at 2026-12-21T22:40:00Z (resuming: true)",
		line,
		line,
		finalLine,
	}, "\n")
	var input strings.Builder
	var gaps reportGaps
	warnings := readSessionStream(&input, strings.NewReader(log), final, &gaps)

	if len(gaps.missing) != 0 {
		t.Fatalf("readSessionStream reported gaps: %v", gaps.why)
	}
	if got := strings.Count(input.String(), "[Earlier attempt 1] "+repeated); got != 1 {
		t.Fatalf("earlier attempt text occurred %d times:\n%s", got, input.String())
	}
	if got := strings.Count(input.String(), "\n"+repeated+"\n"); got != 1 {
		t.Fatalf("latest attempt text occurred %d times without a label:\n%s", got, input.String())
	}
	if len(warnings) != 1 || warnings[0] != "transient warning" {
		t.Fatalf("warnings = %v, want one unique warning", warnings)
	}
	if strings.Contains(input.String(), final) {
		t.Fatalf("final result was repeated in session input:\n%s", input.String())
	}
}

type failingSessionReadSeeker struct {
	*strings.Reader
	pass     int
	failPass int
	failed   bool
}

func (r *failingSessionReadSeeker) Read(p []byte) (int, error) {
	if r.pass == r.failPass && !r.failed {
		r.failed = true
		return 0, errors.New("test read failure")
	}
	return r.Reader.Read(p)
}

func (r *failingSessionReadSeeker) Seek(offset int64, whence int) (int64, error) {
	position, err := r.Reader.Seek(offset, whence)
	if err == nil && offset == 0 && whence == io.SeekStart {
		r.pass++
	}
	return position, err
}

func TestReportSessionReportsEitherPassErrorOnce(t *testing.T) {
	const log = "[NightAgent] attempt at 2026-12-21T22:39:00Z (resuming: false)\n" +
		`{"type":"assistant","message":{"content":[{"type":"text","text":"kept text"}]}}`
	for _, failPass := range []int{1, 2} {
		t.Run(fmt.Sprintf("pass_%d", failPass), func(t *testing.T) {
			reader := &failingSessionReadSeeker{Reader: strings.NewReader(log), pass: 1, failPass: failPass}
			var input strings.Builder
			var gaps reportGaps
			readSessionStream(&input, reader, "", &gaps)
			if len(gaps.missing) != 1 || gaps.missing[0] != "session" {
				t.Fatalf("gaps = %#v, want one session gap", gaps)
			}
			if failPass == 1 && !strings.Contains(input.String(), "kept text") {
				t.Fatalf("second pass did not continue after first-pass error: %q", input.String())
			}
		})
	}
}

// readReportTemplate parses a report template from its file.
func readReportTemplate(path string) (*template.Template, error) {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseReportTemplate(path, text)
}

func TestReportTemplateIsDarkOfflineAndComplete(t *testing.T) {
	parsed, err := readReportTemplate(filepath.Join("templates", "report.html"))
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
		Timeline:     []span{{Label: "Working · 4 m 12 s", Class: "work", Width: 75}, {Label: "Usage-limit wait · 1 m", Class: "wait", Width: 25}},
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
		"color-scheme:dark", "--ink-950:#090b18", "@media(max-width:619px)", `font-family:"Space Grotesk"`, `font-family:"JetBrains Mono"`,
		`<svg class="mark-icon" viewBox="0 0 24 24"`,
		`<h1 class="mono">1b-refactor.md</h1>`, "Split the budget module", "The refactor is mostly complete.",
		"Inject the clock", "Tests can control time.", "The type check fails.",
		"Restore the public exports.", "Check &lt;script&gt;alert(1)&lt;/script&gt; against the log.",
		"2026-12-21_2239", "1b-refactor.md", "failed", "2 attempts", "1 usage-limit wait",
		"/ Report<", ">Usage-limit wait<",
		"21 Dec · 22:39 UTC", "21 Dec · 22:43 UTC", "night/legacy", "codex", "session-123",
		"Working · 4 m 12 s", "Usage-limit wait · 1 m", "<strong>4 m 12 s</strong> elapsed", "qwen3.8-27b", "2 model calls",
		"120 input tokens / 30 output tokens", "USD 0.125",
		`href="../../results/2026-12-21_2239/1b-refactor.md"`,
		`href="/night/#step/2026-12-21_2239/1b-refactor.md"`,
		`href="/night/#step/2026-12-21_2239/1b-refactor.md/rerun"`,
		`href="../../results/2026-12-21_2239/1b-refactor.diff"`,
		`href="https://github.com/example/nightagent/pull/42"`,
		"Failure to resolve",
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
	data.Step.Status = "done"
	data.Summary.NeedsAttention = []string{"Approve the release."}
	output.Reset()
	must(t, parsed.Execute(&output, data))
	if doneHTML := output.String(); !strings.Contains(doneHTML, "Worth a look") || strings.Contains(doneHTML, "Needs review") {
		t.Fatal("done follow-up has the wrong heading")
	}

	old := filepath.Join(t.TempDir(), "report.html")
	write(t, old, `<!doctype html><title>{{.Step.Status}}</title>`)
	legacy, err := readReportTemplate(old)
	must(t, err)
	output.Reset()
	must(t, legacy.Execute(&output, data))
	if output.String() != "<!doctype html><title>done</title>" {
		t.Fatalf("older report template rendered %q", output.String())
	}
}

func TestNightOverviewMatchesSite(t *testing.T) {
	started := time.Date(2026, 12, 21, 22, 39, 0, 0, time.UTC)
	night := run{ID: "2026-12-21_2239", Steps: []*step{
		{Name: "1a-wait.md", Slug: "wait", Chain: "a", Status: "waiting_for_budget", Attempts: 2, Waits: 1, Started: started, Finished: started.Add(72 * time.Second)},
		{Name: "2b-next.md", Slug: "next", Chain: "b", Status: "not_started"},
	}}
	var output bytes.Buffer
	must(t, indexTemplate.Execute(&output, night))
	html := output.String()
	for _, want := range []string{"color-scheme:dark", "#090b18", "#0e1022", "#2b3055", "#ecedf6", "font-family:Space Grotesk", "font-family:JetBrains Mono", "usage-limit wait", "not started", "1 m 12 s", "small{display:block;font-size:12px;"} {
		if !strings.Contains(html, want) {
			t.Errorf("night overview is missing %q", want)
		}
	}
}

// TestZoneLabel: a report names the zone of a time as the app does.
func TestZoneLabel(t *testing.T) {
	winter := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	summer := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		zone string
		at   time.Time
		want string
	}{
		{"UTC", winter, "UTC"},
		{"Europe/London", winter, "GMT"},
		{"Europe/Helsinki", winter, "GMT+2"},
		{"America/Bogota", winter, "GMT-5"},
		{"Asia/Kolkata", winter, "GMT+5:30"},
		{"Europe/Berlin", summer, "GMT+2"},
		{"Europe/Dublin", summer, "GMT+1"},
		{"Asia/Shanghai", winter, "GMT+8"},
		{"America/New_York", summer, "EDT"},
		{"America/Phoenix", winter, "MST"},
		{"America/Regina", winter, "CST"},
		{"America/Mazatlan", winter, "GMT-7"},
		{"America/Hermosillo", winter, "GMT-7"},
		{"America/Whitehorse", winter, "GMT-7"},
	} {
		zone, err := time.LoadLocation(test.zone)
		if err != nil {
			t.Fatal(err)
		}
		if got := zoneLabel(test.at.In(zone)); got != test.want {
			t.Errorf("%s is %q, want %q", test.zone, got, test.want)
		}
	}
}
