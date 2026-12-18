package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type overrides struct {
	Workdir    string   `yaml:"workdir" json:"workdir,omitempty"`
	Repo       string   `yaml:"repo" json:"repo,omitempty"`
	Model      string   `yaml:"model" json:"model,omitempty"`
	ExtraArgs  []string `yaml:"extra_args" json:"extra_args,omitempty"`
	Timeout    string   `yaml:"timeout" json:"timeout,omitempty"`
	MaxRetries *int     `yaml:"max_retries" json:"max_retries,omitempty"`
	SkipReport bool     `yaml:"skip_report" json:"skip_report,omitempty"`
}
type prompt struct {
	Name    string    `json:"name"`
	Chain   string    `json:"chain"`
	Order   int       `json:"order"`
	Slug    string    `json:"slug"`
	Issue   string    `json:"issue,omitempty"`
	Ignored bool      `json:"ignored,omitempty"`
	Body    string    `json:"-"`
	Raw     []byte    `json:"-"`
	Options overrides `json:"options"`
}

func parsePrompt(pattern *regexp.Regexp, name string, raw []byte) prompt {
	p := prompt{Name: name, Raw: raw, Slug: strings.TrimSuffix(name, ".md")}
	m := pattern.FindStringSubmatch(name)
	if m == nil {
		p.Ignored = true
		p.Issue = "Filename does not match the configured pattern"
		return p
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		p.Issue = "Invalid step number"
		return p
	}
	p.Order = n
	p.Chain = m[2]
	if p.Chain == "" {
		p.Chain = "default"
	}
	if m[3] != "" {
		p.Slug = m[3]
	}
	body := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if strings.HasPrefix(body, "---\n") {
		lines := strings.Split(body, "\n")
		close := 0
		for i, line := range lines[1:] {
			if line == "---" {
				close = i + 1
				break
			}
		}
		if close == 0 {
			p.Issue = "Front matter is missing its closing delimiter"
			return p
		}
		if err = decodeYAML([]byte(strings.Join(lines[1:close], "\n")), &p.Options); err != nil {
			p.Issue = err.Error()
			return p
		}
		body = strings.Join(lines[close+1:], "\n")
	}
	p.Body = body
	if p.Options.Timeout != "" {
		if d, err := time.ParseDuration(p.Options.Timeout); err != nil || d <= 0 {
			p.Issue = "timeout must be a positive duration"
		}
	}
	if p.Options.MaxRetries != nil && *p.Options.MaxRetries < 0 {
		p.Issue = "max_retries must be nonnegative"
	}
	if strings.TrimSpace(body) == "" {
		p.Issue = "Prompt is empty"
	}
	return p
}

func scanPrompts(s *settings, dir string) ([]prompt, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	items := make([]prompt, 0, len(entries))
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	for _, entry := range entries {
		if !safeName(entry.Name()) || !entry.Type().IsRegular() {
			continue
		}
		if !pattern.MatchString(entry.Name()) {
			items = append(items, parsePrompt(pattern, entry.Name(), nil))
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		items = append(items, parsePrompt(pattern, entry.Name(), b))
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Chain == b.Chain {
			return a.Order < b.Order
		}
		return a.Chain < b.Chain
	})
	for i := 1; i < len(items); i++ {
		a, b := &items[i-1], &items[i]
		if !a.Ignored && !b.Ignored && a.Chain == b.Chain && a.Order == b.Order {
			issue := fmt.Sprintf("Duplicate step %d in chain %s", a.Order, a.Chain)
			a.Issue = issue
			b.Issue = issue
		}
	}
	repos := map[string]string{}
	for i := range items {
		p := &items[i]
		if p.Ignored || p.Issue != "" {
			continue
		}
		repo := p.Options.Repo
		if repo == "" {
			repo = s.str("chains", "repo")
		}
		if repo != "" {
			repo = s.path(repo)
		}
		if previous, ok := repos[p.Chain]; ok && repo != previous {
			p.Issue = "Each chain must use a single repository"
		} else {
			repos[p.Chain] = repo
		}
	}
	return items, nil
}
