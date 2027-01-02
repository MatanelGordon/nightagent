package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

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
	// RequiresSuccess is nil when the prompt does not say it (requires_success.go).
	RequiresSuccess *bool `yaml:"requires_success" json:"requires_success,omitempty"`
	// OutputDir is where new files go. Like Repo, it is not in run.json, so that
	// an empty value stays different from a missing key: the archived prompt has it.
	OutputDir yaml.Node `yaml:"output_dir" json:"-"`
	// Project is the ID of the project that the prompt works in. Like OutputDir,
	// it is not in run.json: the archived prompt has it (projects_resolve.go).
	Project yaml.Node `yaml:"project" json:"-"`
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
	WorkFolder  string         `json:"-"` // where the harness starts, set when the step runs
	Project     promptProject  `json:"-"` // what the harness is told of its project, set when the step runs
	Output      promptOutput   `json:"-"` // what the attempt found out about the folder for new files (output_own.go)
	HasFiles    bool           `json:"has_files,omitempty"`
	// OriginalLeft is the place where the original of a copy from the chain stays.
	OriginalLeft string `json:"-"`
	// RequiresSuccess is what its front matter says, or its entry of the chain.
	RequiresSuccess bool `json:"requires_success,omitempty"`
	// ProjectChoice is applied to Options already (projects_choice.go).
	ProjectChoice *projectChoice `json:"-"`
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
	p.RequiresSuccess = p.Options.RequiresSuccess != nil && *p.Options.RequiresSuccess
	return p
}

// frontMatter is the YAML between the two --- lines and the text after them.
// closed is false when the second line is missing.
func frontMatter(text string) (front, body string, closed bool) {
	lines := strings.Split(text, "\n")
	for i, line := range lines[1:] {
		if line == "---" {
			return strings.Join(lines[1:i+1], "\n"), strings.Join(lines[i+2:], "\n"), true
		}
	}
	return "", "", false
}

// parseMarkdown splits optional YAML front matter from the prompt body and
// validates both. The issue is empty when the prompt can run.
func parseMarkdown(raw []byte) (body string, options overrides, issue string) {
	body = strings.ReplaceAll(string(raw), "\r\n", "\n")
	unread := body
	if strings.HasPrefix(body, "---\n") {
		front, rest, closed := frontMatter(body)
		if !closed {
			return "", options, "Front matter is missing its closing delimiter"
		}
		if err := decodeYAML([]byte(front), &options); err != nil {
			return "", options, err.Error()
		}
		body, unread = rest, unreadAfter(front, rest)
	}
	if !options.hasProject() && hiddenProject(unread) {
		issue = "project is not read: the front matter must be one block at the very start of the text that begins with --- alone on its line, without a byte order mark or a space"
	}
	if options.Timeout != "" && !positiveDuration(options.Timeout) {
		issue = "timeout must be a positive duration"
	}
	if options.MaxRetries != nil && *options.MaxRetries < 0 {
		issue = "max_retries must be nonnegative"
	}
	if problem := outputDirIssue(options); problem != "" {
		issue = problem
	}
	if problem := projectIssue(options); problem != "" {
		issue = problem
	}
	if strings.TrimSpace(body) == "" {
		issue = "Prompt is empty"
	}
	return body, options, issue
}

var (
	// keyLine is a line with a key of the front matter, and projectLine one with project.
	keyLine     = regexp.MustCompile(`^[{"' \t]*(` + strings.Join(frontMatterKeys(), "|") + `)["']?[ \t]*:`)
	projectLine = regexp.MustCompile(`^[{"' \t]*project["']?[ \t]*:`)
	// documentLine ends a YAML document inside the front matter.
	documentLine = regexp.MustCompile(`^(---|\.\.\.)([ \t]|$)`)
)

func frontMatterKeys() []string {
	var keys []string
	options := reflect.TypeOf(overrides{})
	for i := range options.NumField() {
		keys = append(keys, options.Field(i).Tag.Get("yaml"))
	}
	return keys
}

// unreadAfter is the text that no option was read from: what is behind the front
// matter, and the part of it behind a line that ends its first YAML document.
func unreadAfter(front, rest string) string {
	lines := strings.Split(front, "\n")
	for i, line := range lines {
		if documentLine.MatchString(line) {
			return "---\n" + strings.Join(lines[i+1:], "\n") + "\n---\n" + rest
		}
	}
	return rest
}

// hiddenProject says that a text which was not read as front matter begins with
// front matter that names a project: a byte order mark, a space, an empty line or
// another block kept it from being read. Such a prompt would run in another
// folder, so it is refused. What follows the --- counts as front matter when it
// begins with one of its keys. Any other text stays a prompt as it is, because a
// text can begin with a rule.
func hiddenProject(text string) bool {
	marked, begun := false, false
	for _, line := range strings.Split(text, "\n") {
		content := strings.TrimFunc(line, func(r rune) bool { return r == '\ufeff' || unicode.IsSpace(r) })
		switch {
		case content == "---" || content == "...":
			if begun {
				return false
			}
			marked = true
		case content == "" || marked && strings.HasPrefix(content, "#"):
		case !marked || !begun && !keyLine.MatchString(content):
			return false
		case projectLine.MatchString(content):
			return true
		default:
			begun = true
		}
	}
	return false
}

func positiveDuration(text string) bool {
	d, err := time.ParseDuration(text)
	return err == nil && d > 0
}

var promptOptionLine = regexp.MustCompile(`(?m)^(timeout|max_retries):.*$`)

// promptSaveIssue refuses a wrong timeout or max_retries before any store writes
// the text. Each is read on its own line, whatever else is wrong. Any other problem
// is saved and shown with the prompt: the editor has no field to mend it.
func promptSaveIssue(content string) *scheduleError {
	text := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return nil
	}
	front, _, _ := frontMatter(text)
	for _, line := range promptOptionLine.FindAllString(front, -1) {
		var option struct {
			Timeout    *string `yaml:"timeout"`
			MaxRetries *int    `yaml:"max_retries"`
		}
		err := yaml.Unmarshal([]byte(line), &option)
		switch {
		case !strings.HasPrefix(line, "timeout"):
			if err != nil || option.MaxRetries != nil && *option.MaxRetries < 0 {
				return fieldError("invalid_prompt", "max_retries", "Max retries must be zero or a positive whole number.")
			}
		case err != nil || option.Timeout != nil && *option.Timeout != "" && !positiveDuration(*option.Timeout):
			return fieldError("invalid_prompt", "timeout", "Timeout must be a positive duration, such as 25m or 1h15m.")
		}
	}
	return nil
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
