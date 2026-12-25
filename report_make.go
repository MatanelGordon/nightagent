package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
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
	ready := fields{"duration_s": secondsSince(start, time.Now()), "calls": model.calls, "model": s.str("report", "model"), "estimated_tokens": model.tokenizerUnavailable}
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
	readSession(&input, filepath.Join(root, ".state", j.step+".log"), p, final, &gaps)
	input.WriteString("\nFinal result:\n")
	input.WriteString(final)
	defer model.client.CloseIdleConnections()
	data, err := model.summarize(ctx, input.String())
	if err != nil {
		return gaps, err
	}
	if data.plain {
		gaps.add("summary", "the model did not give the summary in its form, so the report shows the plain text")
	}
	report := reportData{Run: j.run, Step: p, Summary: data, Model: s.str("report", "model"), Calls: model.calls, Usage: model.usage, Timeline: timeline(p), Font: reportFont(), PullRequests: pullRequests(final),

		Raw:    "../../results/" + url.PathEscape(j.run) + "/" + url.PathEscape(outputName(j.step, ".md")),
		Detail: base + "/#step/" + url.PathEscape(j.run) + "/" + url.PathEscape(j.step),
		Rerun:  base + "/#step/" + url.PathEscape(j.run) + "/" + url.PathEscape(j.step) + "/rerun"}
	if _, statErr := os.Stat(filepath.Join(root, outputName(j.step, ".diff"))); statErr == nil {
		report.Patch = "../../results/" + url.PathEscape(j.run) + "/" + url.PathEscape(outputName(j.step, ".diff"))
	}
	t, err := template.ParseFiles(s.path(s.str("report", "html_template")))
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
func readSession(input *strings.Builder, path string, p step, final string, gaps *reportGaps) {
	if p.Output != nil && p.Output.State == "removed" {
		gaps.add("session_removed", fmt.Sprintf("the session was removed %d days after the run", p.Output.KeepDays))
		return
	}
	if p.Output != nil && p.Output.State == "cut" {
		gaps.add("session_cut", fmt.Sprintf("the session was cut at its limit of %d MB per attempt", p.Output.LimitMB))
	}
	f, err := os.Open(path)
	if err != nil {
		gaps.add("session", "the session could not be read: "+err.Error())
		return
	}
	defer f.Close()
	seen := map[string]bool{final: true, "": true}
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 65536), 32<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "[NightAgent]") || strings.HasPrefix(line, "[stderr]") {
			input.WriteString(line + "\n")
		}
		for _, text := range readHarnessLine(line).texts {
			if text = reportText(text); !seen[text] {
				seen[text] = true
				input.WriteString(text + "\n\n")
			}
		}
	}
	if err = scanner.Err(); err != nil {
		gaps.add("session", "the session could be read only in part: "+err.Error())
	}
}

var indexTemplate = template.Must(template.New("index").Funcs(template.FuncMap{
	"reportName": func(name string) string { return outputName(name, ".html") },
	"rawName":    func(name string) string { return outputName(name, ".md") },
	"label":      func(status string) string { return strings.ReplaceAll(status, "_", " ") },
}).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Night overview · {{.ID}}</title>
<style>
:root{color-scheme:light;font-family:Inter,system-ui,sans-serif;background:#f3f4f8;color:#171a33}
*{box-sizing:border-box}body{margin:0}main{max-width:920px;margin:auto;padding:32px 20px 48px}
header{background:#171833;color:#f9f9ff;border-left:5px solid #e4b752;border-radius:16px;padding:26px 28px;margin-bottom:18px}
header p{margin:0;color:#f6cc79;font-size:.78rem;font-weight:700}h1{margin:8px 0 0;font-size:clamp(1.5rem,4vw,2.2rem);letter-spacing:-.03em;overflow-wrap:anywhere}
article{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:12px;background:#fff;border:1px solid #dadde9;border-radius:12px;padding:16px 18px;margin:10px 0}
strong{overflow-wrap:anywhere}small{display:block;margin-top:4px;color:#565c76}nav{display:flex;flex-wrap:wrap;align-items:center;gap:8px}
a{border:1px solid #d7d4ee;border-radius:8px;padding:7px 11px;color:#46358d;font-size:.85rem;font-weight:700;text-decoration:none}a:hover{text-decoration:underline}a:focus-visible{outline:2px solid #5544a9;outline-offset:3px}
.state{font-size:.85rem;text-transform:capitalize}.done{color:#19714a}.failed,.canceled{color:#a52a35}
</style>
</head>
<body>
<main>
<header><p>NightAgent · Night overview</p><h1>{{.ID}}</h1></header>
{{range .Steps}}<article><div><strong>{{.Slug}}</strong><small>Chain {{.Chain}} · {{.Attempts}} {{if eq .Attempts 1}}attempt{{else}}attempts{{end}} · {{.Waits}} {{if eq .Waits 1}}budget wait{{else}}budget waits{{end}}</small></div>
<nav aria-label="{{.Slug}}"><span class="state {{.Status}}">{{label .Status}}</span>{{if eq .Report "ready"}}<a href="{{reportName .Name}}">Report</a>{{end}}{{if .Page}}<a href="../../pages/{{$.ID}}/{{reportName .Name}}">Page</a>{{end}}{{if eq .Status "done"}}<a href="../../results/{{$.ID}}/{{rawName .Name}}">Raw output</a>{{end}}</nav></article>
{{end}}</main>
</body>
</html>
`))

func (e *engine) indexPath(r *run) string {
	return filepath.Join(e.s.folder("responses"), r.ID, "index.html")
}
func (e *engine) updateIndex(r *run) {
	var b bytes.Buffer
	err := indexTemplate.Execute(&b, r)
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
