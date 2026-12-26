package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v4"
)

type overrides struct {
	Workdir string `yaml:"workdir" json:"workdir,omitempty"`
	// Repo is read only to warn that it is gone: NightAgent works for a whole machine.
	// The node tells an empty value from a missing key.
	Repo       yaml.Node `yaml:"repo" json:"-"`
	Model      string    `yaml:"model" json:"model,omitempty"`
	ExtraArgs  []string  `yaml:"extra_args" json:"extra_args,omitempty"`
	Timeout    string    `yaml:"timeout" json:"timeout,omitempty"`
	MaxRetries *int      `yaml:"max_retries" json:"max_retries,omitempty"`
	SkipReport bool      `yaml:"skip_report" json:"skip_report,omitempty"`
}
type prompt struct {
	Name        string         `json:"name"`
	Chain       string         `json:"chain"`
	Order       int            `json:"order"`
	Slug        string         `json:"slug"`
	Issue       string         `json:"issue,omitempty"`
	Ignored     bool           `json:"ignored,omitempty"`
	Body        string         `json:"-"`
	Branch      string         `json:"-"` // what {branch} becomes, set when the step runs
	InRun       bool           `json:"-"` // the step runs in a run, so {branch} is filled even when Branch is empty
	Raw         []byte         `json:"-"`
	Options     overrides      `json:"options"`
	Source      string         `json:"source,omitempty"` // source ID the prompt was read from; "" = folders.inbox
	File        string         `json:"file,omitempty"`   // the file name inside that source; "" when it equals Name (always for folders.inbox)
	RerunOf     *rerunOf       `json:"-"`                // set only on prompts that History runs again
	After       []string       `json:"after,omitempty"`  // names of the prompts this one waits for in its run
	Entry       string         `json:"-"`                // queue entry this prompt came from
	AfterSteps  []stepRef      `json:"-"`                // the steps of earlier runs it waited for in the chain
	Number      int            `json:"-"`                // its number on its line of the chain
	Line        *runLine       `json:"-"`                // the line of an earlier run it carries on
	Preamble    string         `json:"-"`                // text before the body of a new session
	Files       *filesManifest `json:"files,omitempty"`
	FilesDir    string         `json:"-"`
	FilesPath   string         `json:"-"`
	ContextPath string         `json:"-"`
	HasFiles    bool           `json:"has_files,omitempty"`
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
	p.Body, p.Options, p.Issue = parseMarkdown(raw)
	return p
}

const (
	invalidPromptTimeout = "timeout must be a positive duration"
	invalidPromptRetries = "max_retries must be nonnegative"
)

// parseMarkdown splits optional YAML front matter from the prompt body and
// validates both. The issue is empty when the prompt can run.
func parseMarkdown(raw []byte) (body string, options overrides, issue string) {
	body = strings.ReplaceAll(string(raw), "\r\n", "\n")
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
			return "", options, "Front matter is missing its closing delimiter"
		}
		if err := decodeYAML([]byte(strings.Join(lines[1:close], "\n")), &options); err != nil {
			return "", options, err.Error()
		}
		body = strings.Join(lines[close+1:], "\n")
	}
	if options.Timeout != "" {
		if d, err := time.ParseDuration(options.Timeout); err != nil || d <= 0 {
			issue = invalidPromptTimeout
		}
	}
	if options.MaxRetries != nil && *options.MaxRetries < 0 {
		issue = invalidPromptRetries
	}
	if strings.TrimSpace(body) == "" {
		issue = "Prompt is empty"
	}
	return body, options, issue
}

// promptSaveIssue checks the text before any store writes it.
func promptSaveIssue(content string) *scheduleError {
	_, _, issue := parseMarkdown([]byte(content))
	switch issue {
	case "":
		return nil
	case invalidPromptTimeout:
		return fieldError("invalid_prompt", "timeout", "Timeout must be a positive duration, such as 25m or 1h15m.")
	case invalidPromptRetries:
		return fieldError("invalid_prompt", "max_retries", "Max retries must be zero or a positive whole number.")
	default:
		return fieldError("invalid_prompt", "content", quotedYAML.ReplaceAllString(issue, "this value"))
	}
}

// A prompt can be replaced between the inbox listing and a read, or between
// the snapshot and move cleanup. Never follow a replacement link or wait on a pipe.
func readInboxPrompt(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errRefused
	}
	return io.ReadAll(f)
}

func scanPrompts(s *settings, dir string) ([]prompt, error) {
	config := s.defaultSource()
	src, err := openFolderSource(config, sourceEnv{Settings: s})
	if err != nil {
		return nil, err
	}
	folder := src.(*folderSource)
	folder.inbox = dir
	entries, err := folder.List(context.Background())
	if err != nil {
		return nil, err
	}
	return checkPrompts(s, entries, func(entry sourceEntry) ([]byte, error) {
		raw, _, err := folder.Read(context.Background(), entry)
		return raw, err
	}, folder)
}

// scanPromptsWith is scanPrompts with read giving the bytes of each file whose
// name matches chains.pattern.
func scanPromptsWith(s *settings, dir string, read func(name string) ([]byte, error)) ([]prompt, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	listed := make([]sourceEntry, 0, len(entries))
	for _, entry := range entries {
		if !safeName(entry.Name()) || !entry.Type().IsRegular() {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil || !info.Mode().IsRegular() {
			continue
		}
		listed = append(listed, sourceEntry{Name: entry.Name(), Version: folderVersion(info), Size: info.Size(), Changed: info.ModTime()})
	}
	return checkPrompts(s, listed, func(entry sourceEntry) ([]byte, error) { return read(entry.Name) }, filesFromListing(s, entries))
}

// checkPrompts parses and orders a source listing. read is called only for
// names that match chains.pattern; ignored regular files keep their old shape.
func checkPrompts(s *settings, entries []sourceEntry, read func(sourceEntry) ([]byte, error), files promptFilesStore) ([]prompt, error) {
	items := make([]prompt, 0, len(entries))
	pattern := regexp.MustCompile(s.str("chains", "pattern"))
	for _, entry := range entries {
		if !safeName(entry.Name) {
			continue
		}
		if !pattern.MatchString(entry.Name) {
			item := parsePrompt(pattern, entry.Name, nil)
			item.HasFiles = files.HasFiles(item.Name)
			items = append(items, item)
			continue
		}
		b, err := read(entry)
		if err != nil {
			return nil, err
		}
		item := parsePrompt(pattern, entry.Name, b)
		item.HasFiles = files.HasFiles(item.Name)
		items = append(items, item)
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
	return items, nil
}
