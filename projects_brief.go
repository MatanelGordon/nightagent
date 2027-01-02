package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// The brief of a project is what the grill step reads before it asks its
// questions. It is sent to a model, so it has no secret, no path of this
// machine, and nothing from outside the folder of the project and its context
// folder. Agents write in these folders, so nothing in them is trusted.

const (
	briefContextBytes  = 64 << 10 // the texts of the context files together, as they are sent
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
		if p.Context == "" || filepath.IsAbs(p.Context) {
			given = briefContextOf(ctx, s, p, "", hide)
			return
		}
		// This context has its place by the folder of the project, which can be
		// another one by now. projectContext does not look at that.
		<-checked
		switch {
		case problem != nil:
			given = noBriefContext(problem.why)
		case p.Context == managedContext:
			given = briefContextOf(ctx, s, p, filepath.Dir(place.folder), hide)
		default:
			given = briefContextOf(ctx, s, p, place.folder, hide)
		}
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
	case leadsToPrivate(projectContextPath(p), folder):
		return noBriefContext("private")
	}
	given, why := inBriefFolder(ctx, "context", folder, func(root *os.Root) (briefContext, error) { return readBriefContext(ctx, root, hide) })
	if why != "" {
		return noBriefContext(why)
	}
	return given
}

// leadsToPrivate says that links lead from the written path to a folder that a
// brief passes over, or into one. An agent can make such a link. A name that the
// user wrote is a choice, but nothing reads .git.
func leadsToPrivate(written, real string) bool {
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

// openBriefFolder opens the checked folder at path. A link that took its place
// since then is refused.
func openBriefFolder(path string) (*os.Root, error) {
	seen, err := os.Lstat(path)
	if err != nil || !seen.IsDir() {
		return nil, errBriefMoved
	}
	root, err := os.OpenRoot(path + "/") // the slash refuses what is no folder before it is opened
	if err != nil {
		return nil, errBriefMoved
	}
	real, err := filepath.EvalSymlinks(path)
	if opened, statErr := root.Stat("."); err != nil || statErr != nil || real != path || !os.SameFile(seen, opened) {
		_ = root.Close()
		return nil, errBriefMoved
	}
	return root, nil
}

// readBriefScope reads the names of the top folder and its README. A link is
// only a name.
func readBriefScope(ctx context.Context, root *os.Root, hide hideSecrets) (briefScope, error) {
	names, err := briefNames(root, browseRead)
	if err != nil {
		return briefScope{}, err
	}
	scope := briefScope{Entries: []string{}, Readme: briefReadme(root, names, hide), Readable: true}
	for _, name := range names {
		switch {
		case ctx.Err() != nil:
			return briefScope{}, ctx.Err()
		case !shownFolder(name) || keptSecretName(name):
		case len(scope.Entries) == briefEntries:
			scope.More++
		default:
			entry := hide(name)
			if info, err := root.Lstat(name); err == nil && info.IsDir() {
				entry += "/"
			}
			scope.Entries = append(scope.Entries, entry)
		}
	}
	return scope, nil
}

// briefNames are the names in the folder, sorted, but no more than most.
func briefNames(root *os.Root, most int) ([]string, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(most)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	slices.Sort(names)
	return names, nil
}

// briefReadme is the start of the README, or "" when there is none to read.
func briefReadme(root *os.Root, names []string, hide hideSecrets) string {
	for _, readme := range []string{"readme.md", "readme.markdown", "readme.txt", "readme.rst", "readme"} {
		for _, name := range names {
			if strings.ToLower(name) != readme {
				continue
			}
			info, err := root.Lstat(name)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			head, err := readBriefFile(root, briefPath{name, info}, briefReadBytes)
			if err != nil {
				return ""
			}
			return readmeStart(head, info.Size() > int64(len(head)), hide)
		}
	}
	return ""
}

// readmeStart hides the secrets before it cuts, because half a secret is not
// recognized. cut says that head is only the start of the file.
func readmeStart(head []byte, cut bool, hide hideSecrets) string {
	head = briefLines(head, cut)
	if !plainText(head) {
		return ""
	}
	text := hide(string(head))
	if cut {
		text += "…"
	}
	if len(text) <= briefReadmeBytes {
		return text
	}
	return string(historyWholeRunes([]byte(text[:briefReadmeBytes-len("…")]))) + "…"
}

// briefLines drops the last line of head when a read cut it off, because it can
// end in half a secret. A text of one line stays.
func briefLines(head []byte, cut bool) []byte {
	if !cut {
		return head
	}
	if end := bytes.LastIndexByte(head, '\n'); end >= 0 {
		return head[:end+1]
	}
	return historyWholeRunes(head)
}

func plainText(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

// briefPath is a file or a folder below a root as it was when it was looked at.
type briefPath struct {
	path string
	info fs.FileInfo
}

// readBriefFile reads at most most bytes of a regular file. os.Root follows a
// link that stays inside, so the file that is open must be the one that was
// looked at.
func readBriefFile(root *os.Root, file briefPath, most int64) ([]byte, error) {
	f, err := root.OpenFile(file.path, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe must not wait
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(file.info, info) {
		return nil, errBriefMoved
	}
	return io.ReadAll(io.LimitReader(f, most))
}

// briefWalk finds the files of a context folder. Names that begin with a dot
// are passed over. Everything else that cannot be given is counted.
type briefWalk struct {
	root    *os.Root
	names   int // how many names it may still look at
	files   []briefPath
	leftOut int
}

func readBriefContext(ctx context.Context, root *os.Root, hide hideSecrets) (briefContext, error) {
	top, err := root.Stat(".")
	if err != nil {
		return briefContext{}, err
	}
	walk := briefWalk{root: root, names: browseRead}
	// The folders nearest to the top come first, so that a big one below them
	// does not use up the names.
	for folders := []briefPath{{".", top}}; len(folders) > 0; folders = folders[1:] {
		if ctx.Err() != nil {
			return briefContext{}, ctx.Err()
		}
		below, err := walk.folder(ctx, folders[0])
		switch {
		case err != nil && folders[0].path == ".":
			return briefContext{}, err
		case err != nil:
			walk.leftOut++
		}
		folders = append(folders, below...)
	}
	return walk.read(ctx, hide)
}

// folder looks at the names in one folder and returns the folders in it. One
// with more names than it may still look at counts as left out.
func (w *briefWalk) folder(ctx context.Context, at briefPath) ([]briefPath, error) {
	infos, err := w.list(ctx, at)
	if err != nil {
		return nil, err
	}
	if len(infos) > w.names {
		infos = infos[:w.names]
		w.leftOut++
	}
	w.names -= len(infos)
	var below []briefPath
	for _, info := range infos {
		name := info.Name()
		switch {
		case strings.HasPrefix(name, "."):
		case !shownFolder(name) || keptSecretName(name):
			w.leftOut++
		case info.IsDir():
			below = append(below, briefPath{path.Join(at.path, name), info})
		case info.Mode().IsRegular():
			w.files = append(w.files, briefPath{path.Join(at.path, name), info})
		default:
			w.leftOut++
		}
	}
	return below, nil
}

// list is what is in one folder, by name, and at most a few more than it may
// still look at. The folder is opened as a folder or not at all, because the
// opening of a pipe that took its place would wait.
func (w *briefWalk) list(ctx context.Context, at briefPath) ([]fs.FileInfo, error) {
	dir, err := w.root.OpenFile(at.path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	if opened, err := dir.Stat(); err != nil || !os.SameFile(at.info, opened) {
		return nil, errBriefMoved
	}
	var infos []fs.FileInfo
	for len(infos) <= w.names {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		some, err := dir.Readdir(briefListStep)
		infos = append(infos, some...)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	slices.SortFunc(infos, func(a, b fs.FileInfo) int { return strings.Compare(a.Name(), b.Name()) })
	return infos, nil
}

// read gives the files that fit, those nearest to the top first. A file is
// given whole or not at all.
func (w *briefWalk) read(ctx context.Context, hide hideSecrets) (briefContext, error) {
	slices.SortFunc(w.files, func(a, b briefPath) int {
		return cmp.Or(cmp.Compare(strings.Count(a.path, "/"), strings.Count(b.path, "/")), strings.Compare(a.path, b.path))
	})
	given, room := briefContext{Files: []briefFile{}, LeftOut: w.leftOut}, briefContextBytes
	for _, seen := range w.files {
		if ctx.Err() != nil {
			return briefContext{}, ctx.Err()
		}
		if len(given.Files) < briefContextFiles {
			if file, ok := briefFileOf(w.root, seen, room, hide); ok {
				given.Files, room = append(given.Files, file), room-len(file.Text)
				continue
			}
		}
		given.LeftOut++
	}
	return given, nil
}

// briefFileOf is the whole file, or false when it is no text, cannot be read or
// has more than room bytes, before or after its secrets are hidden.
func briefFileOf(root *os.Root, seen briefPath, room int, hide hideSecrets) (briefFile, bool) {
	if seen.info.Size() > int64(room) {
		return briefFile{}, false
	}
	b, err := readBriefFile(root, seen, int64(room)+1)
	if err != nil || len(b) > room || !plainText(b) {
		return briefFile{}, false
	}
	file := briefFile{Path: hide(seen.path), Bytes: len(b), Text: hide(string(b))}
	return file, len(file.Text) <= room
}

var (
	secretNameStarts = []string{".env", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", "client_secret", "service-account", "service_account"}
	// secretNameWords are the whole name, or its part before the first dot.
	secretNameWords = []string{"credential", "credentials", "secret", "secrets", "password", "passwords", "passwd", "token", "tokens", "htpasswd", "_netrc"}
	// secretNameEndings count in the middle of a name too, as in terraform.tfstate.backup.
	secretNameEndings = []string{"pem", "key", "p8", "p12", "pfx", "jks", "keystore", "kdbx", "ppk", "asc", "gpg", "tfvars", "tfstate", "env"}
)

// keptSecretName says that a file or folder with this name often holds secrets,
// so that a brief never reads it or names it.
func keptSecretName(name string) bool {
	name = strings.TrimRight(strings.ToLower(name), "~") // the copy that an editor keeps
	parts := strings.Split(name, ".")
	return slices.ContainsFunc(secretNameStarts, func(start string) bool { return strings.HasPrefix(name, start) }) ||
		slices.Contains(secretNameWords, parts[0]) ||
		slices.ContainsFunc(parts[1:], func(ending string) bool { return slices.Contains(secretNameEndings, ending) })
}
