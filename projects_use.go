package main

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

// What uses a project: the steps of runs that have not ended, the prompts of the
// chain and the schedules. A project that is in use is not removed, and its folder
// does not change under a run.

// projectUse is what uses a project. Unknown says why there can be more: then the
// project counts as in use.
type projectUse struct {
	Runs      []projectRunUse      `json:"runs"` // every step in the project of an unfinished run, and a canceled one that still works
	Queue     []projectQueueUse    `json:"queue"`
	Schedules []projectScheduleUse `json:"schedules"` // also one that is off
	Unknown   []string             `json:"unknown"`   // full sentences
}

type projectRunUse struct {
	Run  string `json:"run"`
	Step string `json:"step"`
	// Stopping says that the run has ended, but the harness of this canceled step has not.
	Stopping bool `json:"stopping,omitempty"`
}

type projectQueueUse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type projectScheduleUse struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// used says whether the project is in use. If that cannot be known for sure, the
// project counts as in use: whoever removes a project or its folder relies on it.
func (u *projectUse) used() bool {
	return len(u.Runs)+len(u.Queue)+len(u.Schedules)+len(u.Unknown) > 0
}

// projectUses is one look at what uses each project. What is unknown counts for
// every project.
type projectUses struct {
	byID    map[string]*projectUse
	unknown []string
}

func (u *projectUses) entry(id string) *projectUse {
	if u.byID[id] == nil {
		u.byID[id] = &projectUse{Runs: []projectRunUse{}, Queue: []projectQueueUse{}, Schedules: []projectScheduleUse{}}
	}
	return u.byID[id]
}

// of is what uses the project id. If use cannot be known, the project counts as in
// use, see used.
func (u *projectUses) of(id string) *projectUse {
	use := *u.entry(id)
	use.Unknown = append([]string{}, u.unknown...)
	return &use
}

func (u *projectUses) doubt(sentence string) {
	if sentence != "" {
		u.unknown = append(u.unknown, sentence)
	}
}

// projectUser is a step or a prompt of the chain. Its project is id, when known is
// set, or what read finds in its text, which can be slow.
type projectUser struct {
	what  string // for a person
	then  string // what a person does when its project is not known
	id    string
	known bool
	key   string // of the text in engine.projectTexts
	read  func() (id string, known bool)
	add   func(*projectUse)
}

// textProject is the ID of the project that the front matter of a text names, or
// "". It is not known when the front matter cannot be read as a whole. Any other
// mistake in the text, such as a wrong timeout, changes nothing.
func textProject(raw []byte) (id string, known bool) {
	text, options := strings.ReplaceAll(string(raw), "\r\n", "\n"), overrides{}
	unread := text
	if strings.HasPrefix(text, "---\n") {
		front, rest, closed := frontMatter(text)
		if !closed {
			return "", false
		}
		if err := decodeYAML([]byte(front), &options); err != nil && !errors.Is(err, io.EOF) { // EOF is a block without a key
			return "", false
		}
		unread = unreadAfter(front, rest)
	}
	if !options.hasProject() && hiddenProject(unread) {
		return "", false
	}
	id, _ = options.projectID()
	return id, true
}

// usersInRuns are the steps of the unfinished runs, and a step of a finished one
// whose harness still works, because a cancel does not wait for it. The caller holds
// e.mu.
func (e *engine) usersInRuns() []projectUser {
	var users []projectUser
	s := e.s
	for _, r := range e.runs {
		for _, st := range r.Steps {
			if !r.Finished.IsZero() && e.workers[job{r.ID, st.Name}] == nil {
				continue
			}
			use := projectRunUse{r.ID, st.Name, !r.Finished.IsZero()}
			user := projectUser{what: "the step " + st.Name + " of run " + r.ID, then: "Wait until the run ends, or cancel it.", add: func(u *projectUse) { u.Runs = append(u.Runs, use) }}
			switch {
			case st.Project != nil:
				user.id, user.known = st.Project.ID, true
			case st.ProjectChoice != nil:
				user.id, user.known = st.ProjectChoice.ID, st.ProjectChoice.check() == nil
			case terminal(st.Status):
				continue
			default: // it has no project, or an earlier release made the run and did not say
				user.key, user.read = use.Run+"/"+use.Step, func() (string, bool) {
					raw, size, err := historyCopy(s, use.Run, use.Step, maxRequestBytes+1)
					if err != nil || size > maxRequestBytes {
						return "", false
					}
					return textProject(raw)
				}
			}
			users = append(users, user)
		}
	}
	return users
}

// usersInQueue are the prompts of the chain. The caller holds e.mu.
func (e *engine) usersInQueue() []projectUser {
	var users []projectUser
	s := e.s
	for _, entry := range e.queue.Entries {
		user := projectUser{what: "the prompt " + entry.Name + " in the chain", then: "Remove it from the chain, or save it again.", add: func(u *projectUse) { u.Queue = append(u.Queue, projectQueueUse{entry.ID, entry.Name}) }}
		if entry.Project != nil {
			user.id, user.known = entry.Project.ID, entry.Project.check() == nil
		} else {
			user.key, user.read = entry.ID+" "+entry.Digest, func() (string, bool) {
				raw, tooLarge, err := readQueueAPIPrompt(s, entry)
				if err != nil || tooLarge {
					return "", false
				}
				return textProject(raw)
			}
		}
		users = append(users, user)
	}
	return users
}

// foundText is what a text said of its project.
type foundText struct {
	id    string
	known bool
}

// readProjectTexts reads the texts that say which project they use, and keeps what
// they said for the next look. The caller does not hold e.mu. What is not needed
// any more is dropped.
func (e *engine) readProjectTexts() map[string]foundText {
	found, kept, missing := map[string]foundText{}, map[string]string{}, []projectUser{}
	e.mu.Lock()
	for _, user := range append(e.usersInRuns(), e.usersInQueue()...) {
		id, ok := e.projectTexts[user.key]
		switch {
		case user.read == nil:
		case ok:
			found[user.key], kept[user.key] = foundText{id, true}, id
		default:
			missing = append(missing, user)
		}
	}
	e.projectTexts = kept
	e.mu.Unlock()
	for _, user := range missing {
		id, known := user.read()
		found[user.key] = foundText{id, known}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, user := range missing {
		if text := found[user.key]; text.known {
			e.projectTexts[user.key] = text.id
		}
	}
	return found
}

// addUsers adds these users. A text that came after readProjectTexts is read now.
func (u *projectUses) addUsers(users []projectUser, found map[string]foundText) {
	for _, user := range users {
		id, known := user.id, user.known
		if user.read != nil {
			text, ok := found[user.key]
			if id, known = text.id, text.known; !ok {
				id, known = user.read()
			}
		}
		switch {
		case !known:
			u.doubt("NightAgent cannot tell the project of " + user.what + ". " + user.then)
		case id != "":
			user.add(u.entry(id))
		}
	}
}

// addRuns adds the steps of the runs. The caller holds e.mu.
func (e *engine) addRuns(u *projectUses, found map[string]foundText) {
	u.addUsers(e.usersInRuns(), found)
	if e.fault != nil {
		u.doubt("The state of a run could not be saved, so NightAgent does not know its steps. Check the free space of the results folder, then restart NightAgent.")
	}
}

// addQueue adds the prompts of the chain. The caller holds e.mu.
func (e *engine) addQueue(u *projectUses, found map[string]foundText) {
	u.addUsers(e.usersInQueue(), found)
	if e.queueFault != nil {
		u.doubt("The chain is unavailable, so NightAgent does not know its prompts. See the service log, then restart NightAgent.")
	}
}

// unsafe says that the files of the definition could not be read.
func (d definition) unsafe() bool {
	return d.Files.Prompt == nil && (d.Issue == nil || d.Issue.Code == "unsafe_definition")
}

// addSchedules adds the schedules by their prompts. Options of a definition are
// not enough: they are empty when its settings.json is broken.
func (u *projectUses) addSchedules(found map[string]definition) {
	for _, id := range slices.Sorted(maps.Keys(found)) {
		d := found[id]
		project, known := textProject(d.Files.Prompt)
		if !utf8.Valid(d.Files.Prompt) || bytes.IndexByte(d.Files.Prompt, 0) >= 0 { // in UTF-16 nobody sees the front matter
			known = false
		}
		if d.Files.Prompt == nil { // a folder without prompt.md is fine, one that was not read is not
			known = !d.unsafe()
		}
		switch {
		case !known:
			u.doubt("NightAgent cannot tell the project of the schedule " + id + ". Correct it or remove it from the folder of the schedules.")
		case project != "":
			name := d.Settings.Name
			if name == "" {
				name = id
			}
			use := u.entry(project)
			use.Schedules = append(use.Schedules, projectScheduleUse{id, name, d.Settings.Enabled})
		}
	}
}

const (
	schedulesOff        = "The schedules could not start, so NightAgent does not know them. See the service log, then restart NightAgent."
	schedulesElsewhere  = "The folder of the schedules is not the one that NightAgent opened at its start. If it is on a share, check that the share is mounted. Otherwise restart NightAgent."
	schedulesAway       = "At its start NightAgent found none of the schedules that it knew. If their folder is on a share, check that the share is mounted, then restart NightAgent. If you removed them all yourself, add a schedule, then restart NightAgent."
	schedulesUnreadable = "The folder of the schedules cannot be read. Check that it is there and that NightAgent may open it."
)

// projectUsesNow is what uses each project, for an answer. The list is polled, so
// the schedules are those of the last scan. The caller does not hold e.mu.
func (e *engine) projectUsesNow() *projectUses {
	uses, found := &projectUses{byID: map[string]*projectUse{}}, e.readProjectTexts()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.addRuns(uses, found)
	e.addQueue(uses, found)
	r := e.recurring
	switch {
	case r == nil:
		uses.doubt(schedulesOff)
		return uses
	case r.unreadable != "":
		uses.doubt(r.unreadable)
	case r.away:
		uses.doubt(schedulesAway)
	}
	schedules := map[string]definition{}
	for id, item := range r.items {
		// A missing schedule is in the sentence of r.away, and its prompt cannot be read.
		if item.definition.Revision != "" && !item.missing {
			schedules[id] = item.definition
		}
	}
	uses.addSchedules(schedules)
	return uses
}

// projectsUsable are the IDs of the projects of these options that somebody can
// work in now, by what the list says. The caller holds e.mu.
func (e *engine) projectsUsable(options ...overrides) []string {
	var ids []string
	for _, o := range options {
		if id, _ := o.projectID(); id != "" && e.projectGone(o) == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// projectsGone is 409 not_ready when one of ids has just gone. ids are what
// projectsUsable gave at the first look, so a project that was gone before that is
// not meant. The caller holds e.mu from here to its commit. A start of the inbox or
// of a schedule, and a run that Retry or Rerun opens again, do not ask: their look and
// their commit are one hold, so nothing can go in between, and the step of a project
// that is gone fails and says so.
func (e *engine) projectsGone(ids []string) error {
	for _, id := range ids {
		chosen := &projectChoice{Use: projectUseID, ID: id}
		if problem := e.projectGone(chosen.in(overrides{})); problem != nil {
			return newScheduleError(http.StatusConflict, "not_ready", "The project "+id+" has just gone: "+problem.text+". Nothing was saved. Choose another project and try again.").at("project")
		}
	}
	return nil
}
