package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

type decision struct {
	What string `json:"what"`
	Why  string `json:"why"`
}
type summary struct {
	Title          string     `json:"title"`
	TLDR           string     `json:"tldr"`
	Decisions      []decision `json:"decisions"`
	NeedsAttention []string   `json:"needs_attention"`
	LeftUndone     []string   `json:"left_undone"`
	Notes          string     `json:"notes"`
	plain          bool       // the model did not give this form, so it holds plain text
}

func chunk(text string, limit int, count func(string) int) ([]string, error) {
	if limit < 1 {
		return nil, errors.New("prompt template exceeds available context")
	}
	var chunks []string
	for len(text) > 0 {
		if count(text) <= limit {
			chunks = append(chunks, text)
			break
		}
		low, high := 1, len(text)
		for low <= high {
			middle := low + (high-low)/2
			if count(text[:middle]) <= limit {
				low = middle + 1
			} else {
				high = middle - 1
			}
		}
		cut := high
		for cut > 0 && cut < len(text) && !utf8.RuneStart(text[cut]) {
			cut--
		}
		if cut == 0 {
			return nil, errors.New("a character exceeds the context budget")
		}
		for _, boundary := range []string{"\n\n", "\n", " "} {
			if i := strings.LastIndex(text[:cut], boundary); i >= cut/2 {
				cut = i + len(boundary)
				break
			}
		}
		chunks = append(chunks, text[:cut])
		text = text[cut:]
	}
	return chunks, nil
}
func parseSummary(raw string) (summary, error) {
	var data summary
	var schema struct {
		Title     *string `json:"title"`
		TLDR      *string `json:"tldr"`
		Decisions *[]struct {
			What *string
			Why  *string
		} `json:"decisions"`
		NeedsAttention *[]string `json:"needs_attention"`
		LeftUndone     *[]string `json:"left_undone"`
		Notes          *string   `json:"notes"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&schema); err != nil {
		return data, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return data, errors.New("unexpected text after summary JSON")
	}
	if schema.Title == nil || schema.TLDR == nil || schema.Decisions == nil || schema.NeedsAttention == nil || schema.LeftUndone == nil || schema.Notes == nil || strings.TrimSpace(*schema.Title) == "" || strings.TrimSpace(*schema.TLDR) == "" {
		return data, errors.New("summary requires title, tldr, decisions, needs_attention, left_undone and notes")
	}
	for _, d := range *schema.Decisions {
		if d.What == nil || d.Why == nil {
			return data, errors.New("each decision requires what and why")
		}
	}
	return data, json.Unmarshal([]byte(raw), &data)
}
func (m *reportModel) summarize(ctx context.Context, source string) (summary, error) {
	templates := map[string]string{}
	for _, key := range []string{"map", "reduce", "final"} {
		b, err := os.ReadFile(m.s.path(m.s.str("report", key+"_template")))
		if err != nil {
			return summary{}, err
		}
		templates[key] = string(b)
		if !strings.Contains(string(b), "{input}") {
			return summary{}, fmt.Errorf("%s template needs {input}", key)
		}
	}
	limit := m.s.integer("report", "context_window") - m.s.integer("report", "reserved_output") - 64
	count := func(text string) int { return m.tokens(ctx, text) }
	pass := func(key, input string) (string, error) {
		pattern := templates[key]
		chunks, err := chunk(input, limit, func(part string) int { return count(strings.ReplaceAll(pattern, "{input}", part)) })
		if err != nil {
			return "", err
		}
		var results []string
		for _, part := range chunks {
			text, err := m.complete(ctx, strings.ReplaceAll(pattern, "{input}", part))
			if err != nil {
				return "", err
			}
			results = append(results, text)
		}
		return strings.Join(results, "\n\n"), nil
	}
	final := templates["final"]
	render := func(input string) string { return strings.ReplaceAll(final, "{input}", input) }
	mapped := source
	if count(render(source)) > limit-200 {
		var err error
		mapped, err = pass("map", source)
		if err != nil {
			return summary{}, err
		}
	}
	for rounds := 0; count(render(mapped)) > limit-200; rounds++ {
		if rounds == 12 {
			return summary{}, errors.New("summary did not converge within 12 reduction rounds")
		}
		reduced, err := pass("reduce", mapped)
		if err != nil {
			return summary{}, err
		}
		if len(reduced) >= len(mapped) {
			pieces, err := chunk(mapped, limit-200, func(part string) int { return count(render(part)) })
			if err != nil {
				return summary{}, err
			}
			return summary{Title: "Step summary", TLDR: pieces[0], Notes: "The report model did not compress the complete source. See raw output for full details.", plain: true}, nil
		}
		mapped = reduced
	}
	question := render(mapped)
	for attempt := 0; attempt < 2; attempt++ {
		raw, err := m.complete(ctx, question)
		if err != nil {
			return summary{}, err
		}
		data, err := parseSummary(raw)
		if err == nil {
			return data, nil
		}
		detail := err.Error()
		if len(detail) > 220 {
			detail = detail[:220]
		}
		question = render(mapped) + "\nReturn only valid JSON. Correct this validation error: " + detail
		if count(question) > limit {
			break
		}
	}
	return summary{Title: "Step summary", TLDR: mapped, plain: true}, nil
}

type span struct {
	Label, Class string
	Width        float64
}
type reportData struct {
	Run                       string
	Step                      step
	Summary                   summary
	Timeline                  []span
	Model                     string
	Calls                     int
	Raw, Detail, Rerun, Patch string
	Font                      template.CSS
	PullRequests              []string
	Usage                     modelUsage
}

func timeline(p step) []span {
	var result []span
	total := p.Finished.Sub(p.Started)
	if total <= 0 {
		return result
	}
	for i := 0; i+1 < len(p.Events); i++ {
		a, b := p.Events[i], p.Events[i+1]
		duration := b.At.Sub(a.At)
		if a.At.Before(p.Started) || !a.At.Before(p.Finished) || duration <= 0 {
			continue
		}
		class, label := "idle", "Queued"
		if a.Status == "running" {
			class, label = "work", "Working"
		}
		if a.Status == "waiting_for_budget" {
			class, label = "wait", "Waiting for budget"
		}
		result = append(result, span{fmt.Sprintf("%s · %s", label, duration.Round(time.Second)), class, 100 * float64(duration) / float64(total)})
	}
	return result
}
func reportFont() template.CSS {
	b, err := assets.ReadFile("web/fonts/inter.woff2")
	if err != nil {
		return ""
	}
	return template.CSS("@font-face{font-family:Inter;src:url(data:font/woff2;base64," + base64.StdEncoding.EncodeToString(b) + ") format('woff2');font-weight:100 900;font-display:swap}")
}
