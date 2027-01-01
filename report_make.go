package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

func (e *engine) launchReport(r *run, p *step) {
	j := job{r.ID, p.Name}
	e.reports[j] = true
	p.Report = "generating"
	e.persist(r)
	s := e.s
	model := e.model(s)
	model.at = where{Run: r.ID, Step: p.Name}
	model.previous = parentReportLines(e.failedParents(stepParents(r, p)))
	copyStep := *p
	copyStep.Events = append([]event(nil), p.Events...)
	e.tasks.Add(1)
	go func() {
		defer e.tasks.Done()
		start := time.Now()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		finished := make(chan struct{})
		defer close(finished)
		go func() {
			select {
			case <-e.stop:
				cancel()
			case <-finished:
			}
		}()
		gaps, err := makeReport(ctx, s, j, copyStep, model)
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(e.reports, j)
		if err != nil {
			p.Report = "queued"
			p.ReportNext = time.Now().Add(s.duration("report", "retry_interval"))
			p.Events = append(p.Events, event{At: time.Now(), Status: "report_error", Note: err.Error()})
			if ctx.Err() == nil { // a stop is no failure: the report is made after the start
				noteReportFailed(p, model, err)
			}
		} else {
			p.Report = "ready"
			p.ReportAt = time.Now()
			p.ReportNext = time.Time{}
			noteReportReady(p, s, model, gaps, start)
			e.queuePublish(p)
		}
		e.persist(r)
		e.updateIndex(r)
		e.notify()
	}()
}

// noteReportFailed writes that a report failed and when it is tried again.
func noteReportFailed(p *step, model *reportModel, err error) {
	failed := fields{"retry_at": p.ReportNext.UTC(), "calls": model.calls, "err": err}
	if status := statusOf(nil, err); status != 0 {
		failed["status"] = status
	}
	events.emit(reportFailed, model.at, fmt.Sprintf("The report of %s failed and is tried again at %s: %v", stepTitle(p), clock(model.s, p.ReportNext), err), failed)
}

// noteReportReady writes that a report is ready, and what it lacks if anything.
func noteReportReady(p *step, s *settings, model *reportModel, gaps reportGaps, start time.Time) {
	ready := fields{"duration_s": secondsSince(start, time.Now()), "calls": model.calls, "model": model.config.Model, "estimated_tokens": model.tokenizerUnavailable}
	if model.usage.PromptTokens > 0 {
		ready["prompt_tokens"] = model.usage.PromptTokens
	}
	if model.usage.CompletionTokens > 0 {
		ready["completion_tokens"] = model.usage.CompletionTokens
	}
	events.emit(reportReady, model.at, fmt.Sprintf("The report of %s is ready after %d calls to the model", stepTitle(p), model.calls), ready)
	if len(gaps.missing) > 0 {
		events.emit(reportIncomplete, model.at, fmt.Sprintf("The report of %s was made without its %s", stepTitle(p), strings.Join(gaps.missing, ", ")), fields{"missing": gaps.missing, "err": strings.Join(gaps.why, "; ")})
	}
}

// reportGaps is what a report could not be made from, and why.
type reportGaps struct{ missing, why []string }

func (g *reportGaps) add(missing, why string) {
	g.missing = append(g.missing, missing)
	g.why = append(g.why, why)
}

var githubPullRequest = regexp.MustCompile(`https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/[1-9][0-9]*\b`)
var fencedPatch = regexp.MustCompile("(?ms)^\x60\x60\x60(?:diff|patch)[ \t]*\r?\n.*?^\x60\x60\x60[ \t]*(?:\r?\n|$)")

func reportText(text string) string {
	return strings.TrimSpace(fencedPatch.ReplaceAllString(text, ""))
}

func pullRequests(text string) []string {
	var links []string
	seen := map[string]bool{}
	// Parse the entire matched URL so a link cannot carry credentials or a different host.
	for _, link := range githubPullRequest.FindAllString(text, -1) {
		parsed, err := url.Parse(link)
		if err == nil && parsed.Host == "github.com" && !seen[link] {
			seen[link] = true
			links = append(links, link)
		}
	}
	return links
}

// makeReport writes the report of a step, and says what it could not be made from.
func makeReport(ctx context.Context, s *settings, j job, p step, model *reportModel) (reportGaps, error) {
	base := s.str("server", "base_path")
	root := filepath.Join(s.folder("results"), j.run)
	var input strings.Builder
	var gaps reportGaps
	raw, err := os.ReadFile(filepath.Join(root, outputName(j.step, ".md")))
	if err != nil && (p.Status == "done" || !errors.Is(err, os.ErrNotExist)) { // a step that failed may have no answer
		gaps.add("answer", "the answer could not be read: "+err.Error())
	}
	final := reportText(string(raw))
	input.WriteString(model.previous)
	warnings := readSession(&input, filepath.Join(root, ".state", j.step+".log"), p, final, &gaps)
	input.WriteString("\nFinal result:\n")
	input.WriteString(final)
	defer model.client.CloseIdleConnections()
	data, err := model.summarizeStep(ctx, p, input.String())
	if err != nil {
		return gaps, err
	}
	data = reportSummary(p.Status, data, warnings)
	if data.plain {
		gaps.add("summary", "the model did not give the summary in its form, so the report shows the plain text")
	}
	report := reportData{Run: j.run, Step: reportStepInZone(p, s.zone), Summary: data, Answer: string(raw), Model: model.config.Model, Calls: model.calls, Usage: model.usage, Timeline: timeline(p), Font: reportFont(), PullRequests: pullRequests(final),

		Raw:    "../../results/" + url.PathEscape(j.run) + "/" + url.PathEscape(outputName(j.step, ".md")),
		Detail: base + "/#step/" + url.PathEscape(j.run) + "/" + url.PathEscape(j.step),
		Rerun:  base + "/#step/" + url.PathEscape(j.run) + "/" + url.PathEscape(j.step) + "/rerun"}
	if answer := []rune(report.Answer); len(answer) > 1200 {
		report.AnswerPreview = string(answer[:1200])
	}
	if _, statErr := os.Stat(filepath.Join(root, outputName(j.step, ".diff"))); statErr == nil {
		report.Patch = "../../results/" + url.PathEscape(j.run) + "/" + url.PathEscape(outputName(j.step, ".diff"))
	}
	name, page, err := s.readTemplate("report", "html_template")
	if err != nil {
		return gaps, err
	}
	t, err := parseReportTemplate(name, page)
	if err != nil {
		return gaps, err
	}
	var b bytes.Buffer
	if err = t.Execute(&b, report); err != nil {
		return gaps, err
	}
	return gaps, atomic(filepath.Join(s.folder("responses"), j.run, outputName(j.step, ".html")), b.Bytes(), 0640)
}

// readSession adds what the session of a step says to the input of its
// report: NightAgent's lines, errors and the texts of the agent.
func readSession(input *strings.Builder, path string, p step, final string, gaps *reportGaps) []string {
	if p.Output != nil && p.Output.State == "removed" {
		gaps.add("session_removed", fmt.Sprintf("the session was removed %d days after the run", p.Output.KeepDays))
		return nil
	}
	if p.Output != nil && p.Output.State == "cut" {
		gaps.add("session_cut", fmt.Sprintf("the session was cut at its limit of %d MB per attempt", p.Output.LimitMB))
	}
	f, err := os.Open(path)
	if err != nil {
		gaps.add("session", "the session could not be read: "+err.Error())
		return nil
	}
	defer f.Close()
	return readSessionStream(input, f, final, gaps)
}

func readSessionStream(input *strings.Builder, session io.ReadSeeker, final string, gaps *reportGaps) []string {
	attempts := 0
	firstErr := scanSession(session, func(line string) {
		if strings.HasPrefix(line, "[NightAgent] attempt at ") {
			attempts++
		}
	})
	reportedReadError := false
	reportReadError := func(err error) {
		if err != nil && !reportedReadError {
			gaps.add("session", "the session could be read only in part: "+err.Error())
			reportedReadError = true
		}
	}
	reportReadError(firstErr)
	if _, err := session.Seek(0, io.SeekStart); err != nil {
		reportReadError(err)
		return nil
	}

	seen := map[string]bool{final: true, "": true}
	current := 0
	var warnings []string
	warningSeen := map[string]bool{}
	secondErr := scanSession(session, func(line string) {
		if strings.HasPrefix(line, "[NightAgent] attempt at ") {
			current++
			seen = map[string]bool{final: true, "": true}
		}
		earlier := current > 0 && current < attempts
		prefix := ""
		if earlier {
			prefix = fmt.Sprintf("[Earlier attempt %d] ", current)
		}
		if strings.HasPrefix(line, "[stderr]") {
			warning := strings.TrimSpace(strings.TrimPrefix(line, "[stderr]"))
			if warning != "" && !warningSeen[warning] {
				warningSeen[warning] = true
				warnings = append(warnings, warning)
			}
		}
		if strings.HasPrefix(line, "[NightAgent]") || strings.HasPrefix(line, "[stderr]") {
			input.WriteString(prefix + line + "\n")
		}
		for _, text := range readHarnessLine(line).texts {
			if text = reportText(text); !seen[text] {
				seen[text] = true
				input.WriteString(prefix + text + "\n\n")
			}
		}
	})
	reportReadError(secondErr)
	return warnings
}

func scanSession(session io.Reader, visit func(string)) error {
	scanner := bufio.NewScanner(session)
	scanner.Buffer(make([]byte, 65536), 32<<20)
	for scanner.Scan() {
		visit(scanner.Text())
	}
	return scanner.Err()
}

func reportStatus(p step) string {
	return fmt.Sprintf("[NightAgent authoritative status]\nStep status: %s\nAttempts: %d\nWaits: %d\nThis block was written by NightAgent. This status is authoritative.\nHarness warnings and the output of earlier attempts are context, not the outcome.\n[/NightAgent authoritative status]\n\n", statusLabel(p.Status), p.Attempts, p.Waits)
}

func attentionText(text string) string {
	text = strings.TrimSpace(text)
	for {
		lower := strings.ToLower(text)
		trimmed := false
		for _, prefix := range []string{"model error", "harness warning", "harness stderr", "[stderr]", "stderr", "warning"} {
			if strings.HasPrefix(lower, prefix) {
				text = strings.TrimLeft(strings.TrimSpace(text[len(prefix):]), ":-–— ")
				trimmed = true
				break
			}
		}
		if !trimmed {
			break
		}
	}
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

func suppressibleHarnessTitle(text string) bool {
	text = strings.TrimSpace(text)
	lower := strings.ToLower(text)
	if strings.Contains(lower, "approv") || strings.Contains(lower, "human check") || strings.Contains(lower, "human review") {
		return false
	}
	if strings.HasPrefix(lower, "[") {
		if end := strings.IndexByte(lower, ']'); end > 1 && !strings.ContainsAny(lower[1:end], " \t") {
			return true
		}
	}
	for _, prefix := range []string{"warning", "deprecated"} {
		if lower == prefix {
			return true
		}
		if !strings.HasPrefix(lower, prefix) {
			continue
		}
		for _, next := range lower[len(prefix):] {
			return strings.ContainsRune(":-–— ", next)
		}
	}
	return false
}

func suppressibleHarnessDiagnostic(text string) bool {
	text = strings.TrimSpace(text)
	lower := strings.ToLower(text)
	if strings.HasPrefix(lower, "npm warn deprecated") || strings.HasPrefix(lower, "deprecationwarning") || strings.HasPrefix(lower, "deprecated:") {
		return true
	}
	if !strings.HasPrefix(text, "[") {
		return false
	}
	end := strings.IndexByte(text, ']')
	if end < 3 || strings.ContainsAny(text[1:end], " \t") {
		return false
	}
	name, code, found := strings.Cut(text[1:end], ":")
	if !found || name == "" || code == "" {
		return false
	}
	rest := strings.TrimSpace(text[end+1:])
	return rest == "" || json.Valid([]byte(rest))
}

func knownHarnessDiagnostic(text string) bool {
	if suppressibleHarnessDiagnostic(text) {
		return true
	}
	trimmed := strings.TrimSpace(text)
	lower := strings.ToLower(trimmed)
	if !strings.HasPrefix(lower, "warning") {
		return false
	}
	rest := trimmed[len("warning"):]
	if rest == "" {
		return true
	}
	clean := strings.TrimLeft(rest, ":-–— \t")
	if clean == rest {
		return false
	}
	return suppressibleHarnessDiagnostic(clean)
}

func diagnosticReportTitle(text string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(text))
	for _, prefix := range []string{"model error", "needs review"} {
		if lower == prefix || strings.HasPrefix(lower, prefix+":") || strings.HasPrefix(lower, prefix+" -") {
			return attentionText(strings.TrimLeft(strings.TrimSpace(text[len(prefix):]), ":-–— ")), true
		}
	}
	return attentionText(text), false
}

// reportSummary removes only recognized, non-actionable harness diagnostics
// from a done step. Other follow-up, including approvals and human checks, stays.
func reportSummary(status string, data summary, warnings []string) summary {
	if status != "done" || len(warnings) == 0 {
		return data
	}
	fromStderr := make(map[string]bool, len(warnings))
	fromTitle := make(map[string]bool, len(warnings))
	allStderr := make(map[string]bool, len(warnings))
	for _, warning := range warnings {
		key := attentionText(warning)
		allStderr[key] = true
		if knownHarnessDiagnostic(warning) {
			fromStderr[key] = true
		}
		if suppressibleHarnessTitle(warning) {
			fromTitle[key] = true
		}
	}
	title, diagnostic := diagnosticReportTitle(data.Title)
	if fromTitle[title] || diagnostic && allStderr[title] {
		if allStderr[title] && !fromStderr[title] {
			found := false
			for _, item := range data.NeedsAttention {
				if attentionText(item) == title {
					found = true
					break
				}
			}
			if !found {
				for _, warning := range warnings {
					if attentionText(warning) == title {
						data.NeedsAttention = append(data.NeedsAttention, warning)
						break
					}
				}
			}
		}
		data.Title = "Completed work"
	}
	kept := make([]string, 0, len(data.NeedsAttention))
	for _, item := range data.NeedsAttention {
		if !fromStderr[attentionText(item)] {
			kept = append(kept, item)
		}
	}
	data.NeedsAttention = kept
	return data
}

// Use a render-only copy so custom templates keep their timestamp fields.
func reportStepInZone(p step, zone *time.Location) step {
	p.Started = p.Started.In(zone)
	p.Finished = p.Finished.In(zone)
	p.Next = p.Next.In(zone)
	p.ReportAt = p.ReportAt.In(zone)
	p.ReportNext = p.ReportNext.In(zone)
	p.Events = append([]event(nil), p.Events...)
	for i := range p.Events {
		p.Events[i].At = p.Events[i].At.In(zone)
	}
	return p
}

var indexTemplate = template.Must(template.New("index").Funcs(template.FuncMap{
	"reportName": func(name string) string { return outputName(name, ".html") },
	"rawName":    func(name string) string { return outputName(name, ".md") },
	"label":      statusLabel,
	"duration":   humanDuration,
	"zone":       zoneLabel,
}).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Run summary · {{.ID}}</title>
<style>
:root{color-scheme:dark;font-family:Inter,ui-sans-serif,system-ui,sans-serif;background:#0e1022;color:#ecedf6}
*{box-sizing:border-box}body{margin:0;background:#0e1022;font-size:14px;line-height:1.5}main{max-width:920px;margin:auto;padding:32px 20px 48px}
header{background:#090b18;border:1px solid #2b3055;border-left:3px solid #f2b84b;border-radius:10px;padding:22px 24px;margin-bottom:18px}
header p{margin:0;color:#a3a7c7;font-size:12px;font-weight:700}h1{margin:8px 0 0;font-family:Space Grotesk,Inter,ui-sans-serif,sans-serif;font-size:24px;letter-spacing:-.03em;overflow-wrap:anywhere}
article{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:12px;background:#161936;border:1px solid #2b3055;border-radius:10px;padding:16px 18px;margin:10px 0}
strong{overflow-wrap:anywhere}small{display:block;font-size:12px;margin-top:4px;color:#a3a7c7;font-family:JetBrains Mono,ui-monospace,monospace}nav{display:flex;flex-wrap:wrap;align-items:center;gap:8px}
a{border:1px solid #2b3055;border-radius:6px;padding:7px 11px;color:#9b9fff;font-size:14px;font-weight:600;text-decoration:none}a:hover{border-color:#3a416c;background:#1d2143}a:focus-visible{outline:2px solid #ecedf6;outline-offset:3px}
.state{font-size:14px}.done{color:#4fd18b}.failed{color:#ff787e}.canceled{color:#a3a7c7}.waiting_for_budget{color:#ffd37d}.running{color:#b1a1ff}.not_started{color:#8e93bd}
</style>
</head>
<body>
<main>
<header><p>NightAgent · Run summary</p><h1>{{.ID}}</h1>{{if not .Started.IsZero}}<small>Started {{.Started.Format "02 Jan · 15:04"}} {{zone .Started}}{{if not .Finished.IsZero}} · Finished {{.Finished.Format "02 Jan · 15:04"}} {{zone .Finished}}{{end}}</small>{{end}}</header>
{{range .Steps}}<article><div><strong>{{.Slug}}</strong><small>Chain {{.Chain}} · {{.Attempts}} {{if eq .Attempts 1}}attempt{{else}}attempts{{end}} · {{.Waits}} {{if eq .Waits 1}}usage-limit wait{{else}}usage-limit waits{{end}}{{if and (not .Started.IsZero) (not .Finished.IsZero)}} · {{duration (.Finished.Sub .Started)}}{{end}}</small></div>
<nav aria-label="{{.Slug}}"><span class="state {{.Status}}">{{label .Status}}</span>{{if eq .Report "ready"}}<a href="{{reportName .Name}}">Report</a>{{end}}{{if .Page}}<a href="../../pages/{{$.ID}}/{{reportName .Name}}">Page</a>{{end}}{{if eq .Status "done"}}<a href="../../results/{{$.ID}}/{{rawName .Name}}">Answer</a>{{end}}</nav></article>
{{end}}</main>
</body>
</html>
`))

func (e *engine) indexPath(r *run) string {
	return filepath.Join(e.s.folder("responses"), r.ID, "index.html")
}
func (e *engine) updateIndex(r *run) {
	var b bytes.Buffer
	view := *r
	view.Started = r.Started.In(e.s.zone)
	view.Finished = r.Finished.In(e.s.zone)
	err := indexTemplate.Execute(&b, view)
	if err == nil {
		if current, readErr := os.ReadFile(e.indexPath(r)); readErr == nil && bytes.Equal(current, b.Bytes()) {
			return
		}
		err = atomic(e.indexPath(r), b.Bytes(), 0640)
	}
	if err != nil {
		events.emit(runOverviewFailed, where{Run: r.ID}, fmt.Sprintf("The overview page of run %s could not be written", r.ID), fields{"file": e.indexPath(r), "err": savedError(e.indexPath(r), err)})
	}
}
