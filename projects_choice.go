package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v4"
)

// The project of a queued prompt can be chosen beside its text. The copied text
// stays as it is, because its digest says which file of a source it is.

const (
	projectUsePrompt = "prompt" // the front matter decides; only in a request
	projectUseNone   = "none"
	projectUseID     = "project"
)

// projectChoice is the project chosen for a prompt. Without one (nil) the front
// matter decides. A choice is never changed in place, so copies share it.
type projectChoice struct {
	Use string `json:"use"`
	ID  string `json:"id,omitempty"`
}

var errProjectChoice = errors.New(`project must be {"use":"prompt"}, {"use":"none"} or {"use":"project","id":"web-shop"} with the ID of a project`)

// errStoredChoice is for a file that somebody changed by hand.
var errStoredChoice = errors.New(`the stored choice of a project must be {"use":"none"} or {"use":"project","id":"web-shop"}: leave it out when the front matter decides`)

// check refuses what cannot be stored.
func (c *projectChoice) check() error {
	switch {
	case c == nil || *c == projectChoice{Use: projectUseNone}:
		return nil
	case c.Use == projectUseID && sourceIDPattern.MatchString(c.ID) && !reservedProjectID(c.ID):
		return nil
	}
	return errStoredChoice
}

// asked is the choice that a request with c makes, or nil for the front matter.
func (c *projectChoice) asked() (*projectChoice, error) {
	if c != nil && *c == (projectChoice{Use: projectUsePrompt}) {
		return nil, nil
	}
	if c.check() != nil {
		issue := invalidRequest(errProjectChoice.Error())
		issue.Fields = map[string]string{"project": issue.Message}
		return nil, issue
	}
	return c, nil
}

// in is o with the choice in place of project of the front matter.
func (c *projectChoice) in(o overrides) overrides {
	switch {
	case c == nil:
	case c.Use == projectUseID: // the tag is for the IDs null and true
		o.Project = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: c.ID}
	default:
		o.Project = yaml.Node{}
	}
	return o
}

// after is the choice of a prompt that gets the text sent in place of kept. A
// text that names another project decides itself: whoever wrote it may not know
// of the choice.
func (c *projectChoice) after(kept, sent []byte) *projectChoice {
	if c == nil {
		return nil
	}
	_, before, _ := parseMarkdown(kept)
	_, now, _ := parseMarkdown(sent)
	was, _ := before.projectID()
	if id, err := now.projectID(); err != nil || id != was {
		return nil
	}
	return c
}

// note adds the choice to the fields of an event.
func (c *projectChoice) note(data fields) {
	if c == nil {
		return
	}
	data["project_use"] = c.Use
	if c.ID != "" {
		data["project"] = c.ID
	}
}

// noteProjectChange adds the choice now to the fields, when it is another one
// than before.
func noteProjectChange(before, now *projectChoice, data fields) {
	if before == now || before != nil && now != nil && *before == *now {
		return
	}
	data["project_use"] = projectUsePrompt
	now.note(data)
}

// words say where a prompt with the choice works, for a person, or "" without
// a choice.
func (c *projectChoice) words() string {
	switch {
	case c == nil:
		return ""
	case c.Use == projectUseID:
		return "in the project " + c.ID + ", as chosen beside its text"
	}
	return "in no project, whatever its text says"
}

// endedBy is what a person is told when a new text ended the choice, or "".
func (c *projectChoice) endedBy(text, sent *projectChoice) string {
	if c == nil || text != nil || sent != nil {
		return ""
	}
	return "This prompt was set to work " + c.words() + ". The new text names another project or none, so that choice is gone and the front matter decides."
}

// withProject is the prompt with the choice applied. A workdir that is fine by
// itself can be wrong beside the chosen project. Nothing else checks the choice
// of a run.json, and one that cannot be read must not mean another folder.
func (p prompt) withProject(c *projectChoice) prompt {
	p.ProjectChoice, p.Options = c, c.in(p.Options)
	if c == nil || p.Issue != "" {
		return p
	}
	if p.Issue = projectIssue(p.Options); c.check() != nil {
		p.Issue = errStoredChoice.Error()
	}
	return p
}

// withOptions is the candidate with the options of its text, in which its
// choice is applied.
func (c queueCandidate) withOptions() (queueCandidate, error) {
	_, options, _ := parseMarkdown(c.raw)
	c.options = c.project.in(options)
	if issue := projectIssue(c.options); issue != "" {
		return c, c.projectRefused(issue)
	}
	return c, nil
}

// projectRefused is the answer for a prompt that cannot run because of its project.
func (c queueCandidate) projectRefused(why string) error {
	issue := fieldError("invalid_prompt", "project", "The prompt "+c.origin()+" cannot run: "+why)
	return &startError{Reason: issue.Code, File: c.origin(), Err: issue}
}

// projectGone is why nobody can work in the project of a prompt, by what the list
// says, or nil. Only what a person has to change counts. The caller holds e.mu.
func (e *engine) projectGone(o overrides) *projectProblem {
	_, problem := listedProject(e.s, e.projects.Projects, e.projectsFault, o)
	if problem != nil && slices.Contains([]string{"unknown", "removed", "trashed", "not_ready"}, problem.why) {
		return problem
	}
	return nil
}

// projectsListed refuses a prompt whose project nobody can work in by what the
// list says: a person has to change that first. Anything else is a warning
// (projectWarnings). It is the first look of a request, and projectsGone the last
// one. It does not look at the disk. The caller holds e.mu.
func (e *engine) projectsListed(candidates ...queueCandidate) error {
	for _, c := range candidates {
		id, _ := c.options.projectID()
		if id == "" {
			continue
		}
		if problem := e.projectGone(c.options); problem != nil {
			return c.projectRefused("its project " + id + " cannot be used: " + problem.text)
		}
	}
	return nil
}

// projectWarnings says which projects of prompts that were just added cannot be
// used now, one text for each reason. The projects are looked at together, so a
// slow one takes no time from the others, and no longer than twice
// folderCheckTime, because a dead share never answers. The caller does not hold
// e.mu, and no start waits for it.
func (e *engine) projectWarnings(ctx context.Context, s *settings, prompts ...overrides) []string {
	ctx, cancel := context.WithTimeout(ctx, 2*folderCheckTime)
	defer cancel()
	var ids []string
	named := map[string][]overrides{}
	for _, o := range prompts {
		id, _ := o.projectID()
		if id == "" || slices.ContainsFunc(named[id], func(other overrides) bool { return other.Workdir == o.Workdir }) {
			continue
		}
		if named[id] == nil {
			ids = append(ids, id)
		}
		named[id] = append(named[id], o)
	}
	found := make([][]string, len(ids))
	var wait sync.WaitGroup
	for i, id := range ids {
		wait.Add(1)
		go func() {
			defer wait.Done()
			found[i] = e.warningsOf(ctx, s, id, named[id])
		}()
	}
	wait.Wait()
	return slices.Concat(found...)
}

// warningsOf looks at the project id for each workdir, one after the other, so
// that a dead share holds one look and not one for each workdir.
func (e *engine) warningsOf(ctx context.Context, s *settings, id string, prompts []overrides) []string {
	var warnings []string
	for i, o := range prompts {
		if i > 0 && ctx.Err() != nil {
			break
		}
		_, _, problem := e.projectWorkdir(ctx, s, o)
		if problem == nil {
			continue
		}
		text := "The project " + id + " cannot be used now: " + strings.TrimSuffix(problem.text, ".") + ". If that is still so when the prompt starts, its step fails."
		if !slices.Contains(warnings, text) {
			warnings = append(warnings, text)
		}
	}
	return warnings
}

// queueChangedView is the answer to a PUT of an entry.
type queueChangedView struct {
	queueEntryView
	Warnings []string `json:"warnings,omitempty"`
}
