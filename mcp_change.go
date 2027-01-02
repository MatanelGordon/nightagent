package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The changes that night_plan can prepare. Each looks at the present state,
// says in sentences what would happen, and pins what it saw: the revision of
// the queue, the digests of prompts and files, the state of a run or a step.

func (e *engine) prepareChange(ctx context.Context, args planArgs) (*plannedChange, error) {
	switch args.Action {
	case "add":
		return e.planAdd(ctx, args)
	case "remove":
		return e.planRemove(args)
	case "start":
		return e.planStart(ctx)
	case "rerun":
		return e.planRerun(ctx, args)
	}
	return e.planControl(args)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// planAdd puts one prompt into the chain: a new text, a waiting file, or the
// kept copy of an earlier step.
func (e *engine) planAdd(ctx context.Context, args planArgs) (*plannedChange, error) {
	input, from, err := e.addInput(args)
	if err != nil {
		return nil, err
	}
	files, size, err := plannedFiles(args.Files)
	if err != nil {
		return nil, err
	}
	if args.Content != nil {
		size += len(*args.Content)
	}
	add := func(ctx context.Context, dry bool, tag string, agree func([]queueEntry) error) (queueAdditionResult, error) {
		folder, remove, err := e.writePlannedFiles(files)
		if err != nil {
			return queueAdditionResult{}, err
		}
		defer remove()
		input := input
		input.DryRun = dry
		return e.addToQueue(ctx, queueAddition{input: input, tag: tag, files: folder, agree: agree})
	}
	preview, err := add(ctx, true, "", nil)
	if err != nil {
		return nil, err
	}
	planned := preview.entries[0]
	labels := queueLabels(preview.queue)
	text := fmt.Sprintf("Add %q (%s", planned.Name, plural(int(planned.Bytes), "byte", "bytes"))
	if planned.Files != nil {
		text += ", " + plural(planned.Files.Count, "file", "files")
	}
	text += ") to the chain" + from
	if len(planned.After) == 0 {
		text += ". It waits for no other prompt."
	} else {
		var after []string
		for _, id := range planned.After {
			after = append(after, labels[id])
		}
		text += ", after " + strings.Join(after, " and ") + "." + besideText(preview.queue, planned) + afterFailureText(planned)
	}
	if chosen := planned.Project.words(); chosen != "" {
		text += " It works " + chosen + "."
	}
	change := &plannedChange{bytes: size, steps: []string{text}}
	view, _ := e.queueEntryViewOf(preview.s, preview.queue, planned.ID)
	starts, alone := e.startsWhen(view.When)
	if alone {
		change.steps = append(change.steps, starts)
	} else {
		change.warnings = append(change.warnings, starts)
	}
	change.warnings = append(change.warnings, e.projectWarnings(ctx, preview.s, preview.options...)...)
	change.do = func(ctx context.Context) (map[string]any, error) {
		done, err := add(ctx, false, preview.base, func(entries []queueEntry) error {
			if len(entries) != 1 || entries[0].Digest != planned.Digest || !sameFilesManifest(entries[0].Files, planned.Files) {
				return errPlanChanged("the prompt or its files changed")
			}
			return nil
		})
		if err != nil {
			return nil, planIssue(err)
		}
		entry := done.entries[0]
		return map[string]any{"entry": entry.ID, "label": queueLabels(done.queue)[entry.ID], "name": entry.Name}, nil
	}
	return change, nil
}

// afterFailureText says whether an entry that waits for others runs after one of
// them failed. The flag can come from the helper model of night_ask, so the plan
// has to show it.
func afterFailureText(entry queueEntry) string {
	one := len(entry.After) == 1
	switch {
	case entry.RequiresSuccess && one:
		return " It runs only if the prompt it waits for succeeds."
	case entry.RequiresSuccess:
		return " It runs only if all the prompts it waits for succeed."
	case one:
		return " It also runs if the prompt it waits for fails."
	}
	return " It also runs if a prompt it waits for fails."
}

// besideText names the prompts of q that wait for the same one as entry, and so
// can run at the same time. One that entry waits for itself is not among them.
func besideText(q *queueState, entry queueEntry) string {
	before, _ := queueBehind(q, entry.After)
	labels := queueLabels(q)
	var names []string
	for _, other := range q.Entries {
		if other.ID != entry.ID && !before[other.ID] && slices.ContainsFunc(other.After, func(parent string) bool { return slices.Contains(entry.After, parent) }) {
			names = append(names, fmt.Sprintf("%q", labels[other.ID]+" "+other.Name))
		}
	}
	if len(names) == 0 {
		return ""
	}
	if len(names) > 3 {
		names = append(names[:2], fmt.Sprintf("%d more", len(names)-2))
	}
	return " It runs beside " + strings.Join(names, " and ") + ", when a lane is free."
}

// addInput is the request of the queue API for the arguments of an add, and
// where the prompt comes from in words.
func (e *engine) addInput(args planArgs) (input queuePostInput, from string, err error) {
	origins := 0
	for _, given := range []bool{args.Content != nil, args.File != "", args.Run != "" || args.Step != ""} {
		if given {
			origins++
		}
	}
	if origins != 1 {
		return input, "", badArgument("add needs one origin: name and content, or source and file, or run and step.")
	}
	if args.Source != "" && args.File == "" {
		return input, "", badArgument("source needs file.")
	}
	if len(args.Files) > 0 && args.Content == nil {
		return input, "", badArgument("files go with content only. The files of a waiting or past prompt come along by themselves.")
	}
	name := args.Name
	if name != "" && !strings.HasSuffix(strings.ToLower(name), ".md") {
		name += ".md"
	}
	input = queuePostInput{Name: name, After: args.After, NewChain: len(args.After) == 0, RequiresSuccess: args.RequiresSuccess}
	switch {
	case args.Content != nil:
		if name == "" {
			return input, "", badArgument("content needs a name, such as fix-login.md.")
		}
		input.Content = args.Content
	case args.File != "":
		input.Source, input.File = args.Source, args.File
		from = fmt.Sprintf(" as a copy of %q in source %s, which stays there", args.File, orDefault(args.Source))
	default:
		e.mu.Lock()
		r, p, err := e.lookedUpStep(args.Run, args.Step)
		e.mu.Unlock()
		if err != nil {
			return input, "", err
		}
		input.History = &queueHistoryInput{Run: r.ID, Step: p.Name}
		from = fmt.Sprintf(" as a copy of step %s of run %s", p.Name, r.ID)
	}
	return input, from, nil
}

func orDefault(source string) string {
	if source == "" {
		return defaultSourceID
	}
	return source
}

// startsWhen says when an added prompt starts, and whether it does so by
// itself: who confirms the plan agrees to that too.
func (e *engine) startsWhen(when queueWhen) (text string, alone bool) {
	e.mu.Lock()
	zone, fault := e.s.zone, e.fault != nil
	e.mu.Unlock()
	const sooner = " To run sooner, plan action=start."
	at := ""
	if when.At != nil {
		local := when.At.In(zone)
		at = local.Format("Mon 2006-01-02 15:04 ") + zoneLabel(local)
	}
	switch when.Code {
	case "next":
		if when.Behind != "" {
			return "It then starts by itself after run " + when.Behind + ", if the working hours are still open.", true
		}
		return "It then starts by itself right away, because the working hours are open.", true
	case "after":
		text = "It then starts by itself after " + strings.Join(when.After, " and ")
		if at != "" {
			return text + ", in the working hours, which open " + at + "." + sooner, true
		}
		return text + ", in the working hours.", true
	case "hours":
		return "It then starts by itself when the working hours open, " + at + "." + sooner, true
	case "retry":
		return "The last start failed. NightAgent tries again by itself " + at + ".", true
	case "blocked":
		return "It cannot start: " + when.Issue + ".", false
	}
	if fault {
		return "NightAgent could not save its state, so nothing starts until it is restarted.", false
	}
	return "Nothing starts it by itself, because no weekday is chosen for the working hours. To run it, plan action=start.", false
}

type fileBytes struct {
	path string
	data []byte
}

func plannedFiles(given []planFile) (files []fileBytes, size int, err error) {
	seen := map[string]bool{}
	for i, file := range given {
		if (file.Text == nil) == (file.Base64 == nil) {
			return nil, 0, badArgument("files[%d] needs either text or base64.", i)
		}
		if issue := checkFilesName(file.Path); issue != nil {
			return nil, 0, badArgument("files[%d].path cannot be used: %s.", i, issue.Error())
		}
		if seen[file.Path] {
			return nil, 0, badArgument("files names %q twice.", file.Path)
		}
		seen[file.Path] = true
		var data []byte
		if file.Text != nil {
			data = []byte(*file.Text)
		} else if data, err = base64.StdEncoding.DecodeString(strings.TrimSpace(*file.Base64)); err != nil {
			return nil, 0, badArgument("files[%d].base64 is not base64.", i)
		}
		size += len(data)
		files = append(files, fileBytes{file.Path, data})
	}
	return files, size, nil
}

// writePlannedFiles puts the files of a plan into a folder of their own, from
// which the queue copies them as it does those of a source.
func (e *engine) writePlannedFiles(files []fileBytes) (folder string, remove func(), err error) {
	if len(files) == 0 {
		return "", func() {}, nil
	}
	folder, err = os.MkdirTemp("", "nightagent-mcp-files-*")
	if err != nil {
		return "", nil, err
	}
	remove = func() { _ = os.RemoveAll(folder) }
	for _, file := range files {
		path := filepath.Join(folder, filepath.FromSlash(file.path))
		if err = os.MkdirAll(filepath.Dir(path), 0700); err == nil {
			err = os.WriteFile(path, file.data, 0600)
		}
		if err != nil {
			remove()
			return "", nil, toolFail("invalid_files", "Correct the paths of the files.", "The file %q cannot be written next to the others.", file.path)
		}
	}
	return folder, remove, nil
}

// planIssue names the refusals of a confirm that mean that the plan is old.
func planIssue(err error) error {
	var issue *scheduleError
	if errors.As(err, &issue) && issue.Code == "queue_changed" {
		return errPlanChanged("the chain changed")
	}
	return err
}

func (e *engine) planRemove(args planArgs) (*plannedChange, error) {
	if args.Entry == "" {
		return nil, badArgument("remove needs entry. night_look what=queue lists them.")
	}
	e.mu.Lock()
	q, fault := cloneQueue(e.queue), e.queueFault
	e.mu.Unlock()
	if fault != nil {
		return nil, queueUnavailableError(fault)
	}
	ids, err := queueResolve(q, []string{args.Entry})
	if err != nil {
		return nil, toolFail("not_found", "Call night_look what=queue.", "The chain has no entry %q.", args.Entry)
	}
	entry, _ := queueFind(q, ids[0])
	labels := queueLabels(q)
	change := &plannedChange{steps: []string{fmt.Sprintf("Remove %s %q from the chain. Its text and files in the chain are deleted.", labels[entry.ID], entry.Name)}}
	// The removal uses stepsBefore, so the plan does too.
	e.mu.Lock()
	left := queueWithoutSteps(q, e.stepsBefore, entry.ID)
	e.mu.Unlock()
	for _, after := range left.Entries {
		before, _ := queueFind(q, after.ID)
		if slices.Equal(before.After, after.After) && slices.Equal(before.AfterSteps, after.AfterSteps) {
			continue
		}
		var parents []string
		for _, id := range after.After {
			parents = append(parents, labels[id])
		}
		for _, ref := range after.AfterSteps {
			parents = append(parents, fmt.Sprintf("step %s of run %s", ref.Step, ref.Run))
		}
		waits := "for nothing"
		if len(parents) > 0 {
			waits = "for " + strings.Join(parents, " and ")
		}
		change.steps = append(change.steps, fmt.Sprintf("%s %q then waits %s instead.", labels[after.ID], after.Name, waits))
	}
	if entry.From == "upload" {
		change.warnings = []string{"This prompt was uploaded, so the chain has the only copy. night_look what=prompt shows it."}
	}
	change.do = func(context.Context) (map[string]any, error) {
		if _, _, err := e.dropFromQueue(entry.ID, q.Revision); err != nil {
			return nil, planIssue(err)
		}
		return map[string]any{"entry": entry.ID, "name": entry.Name}, nil
	}
	return change, nil
}

// planRerun runs kept copies of an earlier run again, as a run of their own.
func (e *engine) planRerun(ctx context.Context, args planArgs) (*plannedChange, error) {
	e.mu.Lock()
	r, err := e.lookedUpRun(args.Run)
	var names []string
	if err == nil && args.Step != "" {
		var p *step
		if r, p, err = e.lookedUpStep(args.Run, args.Step); err == nil {
			names = []string{p.Name}
		}
	} else if err == nil {
		for _, p := range r.Steps {
			names = append(names, p.Name)
		}
	}
	owner, s := e.slotOwner(), e.s
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	input := runsPostInput{HistorySteps: &queueHistoryStepsInput{Run: r.ID, Steps: names}}
	candidates, err := e.prepareHistoryCandidates(*input.HistorySteps)
	if err != nil {
		return nil, err
	}
	build, err := e.buildQueueAdditions(&queueState{Revision: newQueueRevision()}, input.queueInput(), candidates)
	if err != nil {
		return nil, err
	}
	if _, err = stageQueueCandidates(ctx, s, candidates, &build, true); err != nil {
		return nil, err
	}
	kept := map[string]queueEntry{}
	for _, entry := range build.entries {
		kept[entry.RerunOf.Step] = entry
	}
	when := "now"
	if owner != nil {
		when = "after run " + owner.ID
	}
	var options []overrides
	var works []string
	for _, candidate := range candidates {
		if chosen := candidate.project.words(); chosen != "" {
			works = append(works, candidate.origin()+" works "+chosen+".")
		}
		if candidate, err = candidate.withOptions(); err != nil {
			return nil, err
		}
		options = append(options, candidate.options)
	}
	change := &plannedChange{steps: []string{fmt.Sprintf("Start a new run %s with %s of run %s: %s. The old answers stay.", when, plural(len(names), "prompt", "prompts"), r.ID, strings.Join(names, ", "))}}
	change.steps, change.warnings = append(change.steps, works...), e.projectWarnings(ctx, s, options...)
	change.do = func(ctx context.Context) (map[string]any, error) {
		body, err := e.startDirectRun(ctx, input, func(items []prompt) error {
			for _, item := range items {
				if item.RerunOf == nil || kept[item.RerunOf.Step].Digest != digest(item.Raw) || !sameFilesManifest(kept[item.RerunOf.Step].Files, item.Files) {
					return errPlanChanged("a kept prompt or its files changed")
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		var started struct {
			ID     string `json:"id"`
			Behind string `json:"behind"`
		}
		if err = json.Unmarshal(body, &started); err != nil {
			return nil, err
		}
		result := map[string]any{"run": started.ID}
		if started.Behind != "" {
			result["behind"] = started.Behind
		}
		return result, nil
	}
	return change, nil
}

// planControl pauses or resumes a run, or cancels a step.
func (e *engine) planControl(args planArgs) (*plannedChange, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var r *run
	var p *step
	var err error
	if args.Action == "cancel" {
		r, p, err = e.lookedUpStep(args.Run, args.Step)
	} else {
		r, err = e.lookedUpRun(args.Run)
	}
	if err != nil {
		return nil, err
	}
	change := &plannedChange{}
	id, paused := r.ID, r.Paused
	switch {
	case !r.Finished.IsZero():
		return nil, toolFail("finished", "", "Run %s has finished, so there is nothing to %s.", id, args.Action)
	case args.Action == "pause" && paused, args.Action == "resume" && !paused:
		return nil, toolFail("nothing_to_do", "", "Run %s is already so.", id)
	case args.Action == "pause":
		change.steps = []string{fmt.Sprintf("Pause run %s: steps that run go on, and no other step starts until it is resumed.", id)}
	case args.Action == "resume":
		change.steps = []string{fmt.Sprintf("Resume run %s: its waiting steps start again.", id)}
	case terminal(p.Status):
		return nil, toolFail("finished", "", "Step %s is over (%s), so there is nothing to cancel.", p.Name, stepState(p.Status))
	default:
		change.steps = []string{fmt.Sprintf("Cancel step %s of run %s (%s). It gives no answer, and what it did so far stays.", p.Name, id, stepState(p.Status))}
		at := slices.Index(r.Steps, p)
		var skipped []string
		for _, i := range runDescendants(r, at) {
			if i != at && !terminal(r.Steps[i].Status) {
				skipped = append(skipped, r.Steps[i].Name)
			}
		}
		if len(skipped) > 0 {
			change.steps = append(change.steps, "These steps wait for it and are skipped: "+strings.Join(skipped, ", ")+".")
		}
	}
	name, status, attempts := "", "", 0
	if p != nil {
		name, status, attempts = p.Name, p.Status, p.Attempts
	}
	change.do = func(context.Context) (map[string]any, error) {
		e.mu.Lock()
		defer e.mu.Unlock()
		r := e.getRun(id)
		if r == nil || !r.Finished.IsZero() {
			return nil, errPlanChanged("the run ended")
		}
		var p *step
		if name != "" {
			if p = r.getStep(name); p == nil || terminal(p.Status) {
				return nil, errPlanChanged("the step ended")
			}
			if p.Status != status || p.Attempts != attempts {
				return nil, errPlanChanged("the step went on, it is now " + stepState(p.Status))
			}
		} else if r.Paused != paused {
			return nil, errPlanChanged("the run was paused or resumed")
		}
		if err := e.control(r, p, args.Action); err != nil {
			return nil, err
		}
		result := map[string]any{"run": id}
		if name != "" {
			result["step"] = name
		}
		return result, nil
	}
	return change, nil
}
