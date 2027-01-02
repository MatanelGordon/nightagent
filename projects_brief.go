package main

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// The brief of a project is what the grill step reads before it asks its
// questions. It is sent to a model, so it has no secret, no path of this
// machine, and nothing from outside the folder of the project and its context
// folder. Agents write in these folders, so nothing in them is trusted.

const (
	briefContextBytes  = 64 << 10 // the paths and texts of the context files together, as they are sent
	briefContextFiles  = 200
	briefEntries       = 200      // the names of the top folder
	briefReadmeBytes   = 4 << 10  // the README as it is sent
	briefReadBytes     = 64 << 10 // what is read of a README or a prompt, so that a secret at the cut is whole
	briefSteps         = 20
	briefListStep      = 256 // the names that are read at a time, with a look at the clock between
	briefAnswers       = 50
	briefQuestionChars = 1000
	briefAnswerChars   = 4000
)

type projectBrief struct {
	Project     briefProject  `json:"project"`
	Description string        `json:"description"`
	Context     briefContext  `json:"context"`
	Scope       briefScope    `json:"scope"`
	Recent      []briefStep   `json:"recent"`
	Answers     []briefAnswer `json:"answers"`
	Skipped     int           `json:"answers_skipped,omitempty"` // lines of the answers file that are no answer
}

type briefProject struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Decisions string `json:"decisions"`
	Machine   string `json:"machine"`
}

type briefContext struct {
	Files   []briefFile `json:"files"`
	LeftOut int         `json:"left_out"`
	Problem string      `json:"problem,omitempty"` // the why of a projectProblem, never its text, which has paths
}

type briefFile struct {
	Path  string `json:"path"`
	Bytes int    `json:"bytes"` // of the file, before its secrets were hidden
	Text  string `json:"text"`
}

type briefScope struct {
	Entries  []string `json:"entries"`
	More     int      `json:"more"`
	Readme   string   `json:"readme"`
	Readable bool     `json:"readable"`
	Problem  string   `json:"problem,omitempty"` // as in briefContext
}

type briefStep struct {
	Run    string     `json:"run"`
	Step   string     `json:"step"`
	Title  string     `json:"title"`
	Status string     `json:"status"`
	At     *time.Time `json:"at"`
	kept   bool       // the run still has its copies
}

type briefAnswer struct {
	Question string    `json:"question"`
	Answer   string    `json:"answer"`
	By       string    `json:"by"`
	At       time.Time `json:"at"`
}

// hideSecrets hides the secrets of one whole text.
type hideSecrets func(string) string

func hiding(s *scrubber) hideSecrets {
	return func(text string) string { return s.fresh().text(text) }
}

// projectBrief answers GET /api/projects/{id}/brief. A project that cannot be
// used has a brief too, without its folders.
func (e *engine) projectBrief(w http.ResponseWriter, r *http.Request, id string) {
	disk, err := e.projectsNow()
	if err != nil {
		respondError(w, r, err)
		return
	}
	i := slices.IndexFunc(disk.Projects, func(p project) bool { return p.ID == id })
	if i < 0 {
		respondError(w, r, projectNotFound())
		return
	}
	s, steps := e.briefSteps(id)
	p, hide := disk.Projects[i], hiding(events.scrubber())
	answers, skipped, err := briefAnswersOf(s, id, hide)
	if err != nil {
		respondError(w, r, err)
		return
	}
	brief := projectBrief{
		Project:     briefProject{ID: p.ID, Name: hide(p.Name), Decisions: p.Decisions, Machine: p.Machine},
		Description: hide(p.Description), Recent: titledSteps(s, steps, hide), Answers: answers, Skipped: skipped,
	}
	brief.Scope, brief.Context = briefFolders(r.Context(), s, p, hide)
	if r.Context().Err() != nil {
		return // The client went away, and that looks like folders that do not answer.
	}
	respond(w, brief)
}

// briefSteps are the newest steps that recorded the project, without titles,
// and the settings that find their copies.
func (e *engine) briefSteps(id string) (*settings, []briefStep) {
	e.mu.Lock()
	defer e.mu.Unlock()
	picks := e.pickSteps(func(_ *run, st *step) bool { return st.Project != nil && st.Project.ID == id })
	slices.SortStableFunc(picks, func(a, b historyPick) int { return stepTime(b.st).Compare(stepTime(a.st)) })
	steps := []briefStep{}
	for _, p := range picks[:min(len(picks), briefSteps)] {
		entry := historyView(e.s, p.r, p.st, time.Time{}, false)
		steps = append(steps, briefStep{Run: entry.Run, Step: entry.Step, Status: entry.Status, At: cmp.Or(entry.Finished, entry.Started), kept: p.r.Archive == nil})
	}
	return e.s, steps
}

// stepTime is when a step ended, else when it began. It is zero for a step that
// waits, which so comes after all that ran.
func stepTime(st *step) time.Time {
	if st.Finished.IsZero() {
		return st.Started
	}
	return st.Finished
}

// titledSteps adds the titles and hides secrets. It reads files, so the caller
// does not hold e.mu.
func titledSteps(s *settings, steps []briefStep, hide hideSecrets) []briefStep {
	name := hiding(logReadNames())
	for i, step := range steps {
		if step.kept {
			steps[i].Title = briefTitle(s, step, hide)
		}
		steps[i].Step = name(step.Step)
	}
	return steps
}

// briefTitle is the title of a step from its copy, or "" when that cannot be read.
func briefTitle(s *settings, step briefStep, hide hideSecrets) string {
	head, size, err := historyCopy(s, step.Run, step.Step, briefReadBytes)
	if err != nil {
		return ""
	}
	cut := size > int64(len(head))
	return historyTitle([]byte(hide(string(briefLines(head, cut)))), cut)
}

func briefAnswersOf(s *settings, id string, hide hideSecrets) ([]briefAnswer, int, error) {
	past, skipped, err := readProjectAnswers(s, id, briefAnswers)
	if err != nil {
		return nil, 0, err
	}
	answers := []briefAnswer{}
	for _, a := range past {
		answers = append(answers, briefAnswer{Question: cutText(hide(a.Question), briefQuestionChars), Answer: cutText(hide(a.Answer), briefAnswerChars), By: a.By, At: a.At})
	}
	return answers, skipped, nil
}

// projectBriefLooks bounds the reading of the folders after they were checked.
var projectBriefLooks = &folderGate{}

// briefFolders reads the folder of the project and its context folder side by
// side, so that one dead share does not take the time of the other.
func briefFolders(ctx context.Context, s *settings, p project, hide hideSecrets) (scope briefScope, given briefContext) {
	chosen := (&projectChoice{Use: projectUseID, ID: p.ID}).in(overrides{})
	if _, problem := listedProject(s, []project{p}, nil, chosen); problem != nil {
		scope, given = noBriefScope(problem.why), noBriefContext("")
		if p.Context != "" {
			given.Problem = problem.why
		}
		return scope, given
	}
	ctx, cancel := context.WithTimeout(ctx, 2*folderCheckTime)
	defer cancel()
	var both sync.WaitGroup
	var place projectPlace
	var problem *projectProblem
	checked := make(chan struct{})
	both.Go(func() {
		place, problem = lookedUpProject(ctx, s, p, "")
		close(checked)
		scope = briefScopeOf(ctx, place, problem, hide)
	})
	both.Go(func() {
		home, why := briefContextHome(ctx, p)
		if why == "" && home != "" {
			// Agents work in this folder, and it can be another one by now.
			// projectContext does not look at that.
			if <-checked; problem != nil {
				why = problem.why
			}
		}
		if why != "" {
			given = noBriefContext(why)
			return
		}
		given = briefContextOf(ctx, s, p, home, hide)
	})
	both.Wait()
	return scope, given
}

func noBriefScope(why string) briefScope { return briefScope{Entries: []string{}, Problem: why} }

func noBriefContext(why string) briefContext { return briefContext{Files: []briefFile{}, Problem: why} }

func briefScopeOf(ctx context.Context, place projectPlace, problem *projectProblem, hide hideSecrets) briefScope {
	if problem != nil {
		return noBriefScope(problem.why)
	}
	scope, why := inBriefFolder(ctx, "scope", place.folder, func(root *os.Root) (briefScope, error) { return readBriefScope(ctx, root, hide) })
	if why != "" {
		return noBriefScope(why)
	}
	return scope
}

// briefContextOf reads the context folder, which must be in the folder home
// unless that is "".
func briefContextOf(ctx context.Context, s *settings, p project, home string, hide hideSecrets) briefContext {
	folder, problem := projectContext(ctx, s, p)
	switch {
	case problem != nil && problem.why != "empty":
		return noBriefContext(problem.why)
	case folder == "":
		return noBriefContext("")
	case home != "" && !contains(home, folder):
		return noBriefContext("moved")
	case leadsToPrivate(p.Context, home, folder):
		return noBriefContext("private")
	}
	given, why := inBriefFolder(ctx, "context", folder, func(root *os.Root) (briefContext, error) { return readBriefContext(ctx, root, hide) })
	if why != "" {
		return noBriefContext(why)
	}
	return given
}

// briefContextHome is the folder that the context folder must stay in: that of
// the project, or the box around it, however the context is written. It is ""
// for a context apart from the project, and why says that nobody answered.
func briefContextHome(ctx context.Context, p project) (home, why string) {
	found := "" // the look below can go on after this function, and then nobody reads it
	homes := []string{p.Path}
	if p.Managed {
		homes = append(homes, filepath.Dir(p.Path))
	}
	in := func(path string) bool {
		i := slices.IndexFunc(homes, func(folder string) bool { return contains(folder, path) })
		if i >= 0 {
			found = homes[i]
		}
		return i >= 0
	}
	if p.Context == "" || in(projectContextPath(p)) || !filepath.IsAbs(p.Context) {
		return found, ""
	}
	// A link above the context can lead into the project, and only then does the
	// context itself lead out of it again.
	err := projectBriefLooks.answer(ctx, "home "+p.Context, func() error {
		for path := p.Context; path != "/"; path = filepath.Dir(path) {
			if real, err := filepath.EvalSymlinks(path); err == nil && in(real) || linkLeads(path, in) {
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return "", "no_answer"
	}
	return found, ""
}

// linkLeads says whether a link at path names a place that is in, at once or
// through more links. It sees the folder of the project by its name, also when
// that is a link itself by now, and does not look at that folder, which can be on
// a share that does not answer.
func linkLeads(path string, in func(string) bool) bool {
	for range 40 { // as many links as the system follows
		target, err := os.Readlink(path)
		if err != nil {
			return false
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		if path = filepath.Clean(target); in(path) {
			return true
		}
	}
	return false
}

// leadsToPrivate says that links lead from the written context to a folder that
// a brief passes over, or into one. An agent can make such a link. A name that
// the user wrote is a choice, but nothing reads .git. Only what is below home
// counts, because the names above it are those of the project.
func leadsToPrivate(written, home, real string) bool {
	if home != "" {
		written, real = strings.TrimPrefix(written, home+"/"), strings.TrimPrefix(real, home)
	}
	chosen := strings.Split(written, "/")
	return slices.ContainsFunc(strings.Split(real, "/"), func(name string) bool {
		return name == ".git" || (strings.HasPrefix(name, ".") || keptSecretName(name)) && !slices.Contains(chosen, name)
	})
}

var errBriefMoved = errors.New("this is not the file or folder that was looked at")

// inBriefFolder runs read in the folder at path, which was checked just now,
// for no longer than ctx. It gives what read found, or why there is nothing.
func inBriefFolder[T any](ctx context.Context, kind, path string, read func(*os.Root) (T, error)) (T, string) {
	var found, none T
	err := projectBriefLooks.answer(ctx, kind+" "+path, func() error {
		root, err := openBriefFolder(path)
		if err != nil {
			return err
		}
		defer func() { _ = root.Close() }()
		found, err = read(root)
		return err
	})
	switch {
	case err == nil:
		return found, ""
	case errors.Is(err, errBriefMoved):
		return none, "moved"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return none, "no_answer"
	}
	return none, "denied"
}
