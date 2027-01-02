package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// boxMove is the project shop, whose folder is about to go to the trash, beside the
// project docs and things of the user, which must never change.
type boxMove struct {
	*clockTest
	byUser bool   // DELETE with files trash moves it, else a sweep when its time is over
	tag    string // what the DELETE sends
	beside map[string]string
}

func newBoxMove(t *testing.T, byUser bool) *boxMove {
	t.Helper()
	m := &boxMove{byUser: byUser, clockTest: newClockTest(t, 7, func(c config) {
		c["recurring"]["enabled"] = true
		c["schedule"]["timezone"] = "UTC"
	})}
	besideProjects(t, m.e, m.s)
	write(t, m.under("beside.txt"), "beside")
	m.folder("shop", "work", "deep", "er")
	m.write("deep/er/file.txt", "deep")
	must(t, os.Symlink("old.txt", filepath.Join(m.box(), "work", "link")))
	datedBox(t, m.box(), clockStart)
	m.now = clockStart.Add(day)
	if !byUser {
		m.sweep(5 * day)
		m.warning(func(w *projectWarning) { w.SeenAt = clockStart.Add(7*day - time.Hour) })
		m.now = clockStart.Add(7 * day)
	}
	m.tag, m.beside = projectTagOf(t, m.e, "shop"), m.neighbours()
	return m
}

// bothWishes runs a test for a sweep and for a DELETE.
func bothWishes(t *testing.T, test func(t *testing.T, byUser bool)) {
	t.Helper()
	t.Run("a sweep", func(t *testing.T) { test(t, false) })
	t.Run("a DELETE", func(t *testing.T) { test(t, true) })
}

// start moves the box. The answer is that of the DELETE, or nil for a sweep.
func (m *boxMove) start() *httptest.ResponseRecorder {
	if m.byUser {
		return send(m.e, "DELETE", "/api/projects/shop", `{"files":"trash"}`, ifMatch(m.tag))
	}
	m.e.sweepProjects(m.now)
	return nil
}

// does sends an action of the project, such as restore, with the tag that it has now.
func (m *boxMove) does(action string) *httptest.ResponseRecorder {
	m.Helper()
	return send(m.e, "POST", "/api/projects/shop/"+action, "{}", ifMatch(projectTagOf(m.T, m.e, "shop")))
}

// neighbours is all that the move has nothing to do with.
func (m *boxMove) neighbours() map[string]string {
	m.Helper()
	all := map[string]string{}
	for _, name := range []string{"docs", "notes", ".staging-other", "beside.txt", projectsMark} {
		maps.Copy(all, exactTree(m.T, m.under(name)))
	}
	return all
}

// boxNow is where the box is, or where it was when it is gone.
func (m *boxMove) boxNow() string {
	m.Helper()
	if p := m.listed(); p.Trash != nil {
		if path := m.under(trashFolder, p.Trash.Name); lstatInode(m.T, path) != 0 {
			return path
		}
	}
	return m.box()
}

// lstatInode is the inode of a name, also of a link, or 0 when nothing has the name.
func lstatInode(t *testing.T, path string) uint64 {
	t.Helper()
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0
	}
	must(t, err)
	return inodeOf(info)
}

// everything is all in the projects folder by its inode: in which folder it is, and what
// it holds. Only what is directly in the projects folder or in the trash may get another
// name.
func (m *boxMove) everything() map[uint64]string {
	m.Helper()
	all, root := map[uint64]string{}, m.under()
	for path, holds := range exactTree(m.T, root) {
		if path == root || path == m.under(trashFolder) {
			continue
		}
		if in := filepath.Dir(path); in == root || in == m.under(trashFolder) {
			info, err := os.Lstat(path)
			must(m.T, err)
			if holds = info.Mode().String(); info.Mode().IsRegular() {
				holds += string(mustRead(m.T, path))
			}
		} else {
			holds = fmt.Sprintf("%d/%s %s", lstatInode(m.T, in), filepath.Base(path), holds)
		}
		all[lstatInode(m.T, path)] = holds
	}
	return all
}

// wantKept fails when something of before is lost, changed or in another folder.
func (m *boxMove) wantKept(when string, before map[uint64]string) {
	m.Helper()
	after := m.everything()
	for inode, was := range before {
		if after[inode] != was {
			m.Errorf("%s: lost or changed: %s, now %q", when, was, after[inode])
		}
	}
}

// wantSettled fails unless the move has ended: the file, the engine and the folders say
// the same, and what was the box is where the state says. Nothing of the neighbours
// changed. Without a state it may be active or trashed.
func (m *boxMove) wantSettled(when, state string, box uint64) project {
	m.Helper()
	p := savedProject(m.T, m.s, "shop")
	file, err := json.Marshal(p)
	must(m.T, err)
	if known, err := json.Marshal(m.listed()); err != nil || string(known) != string(file) {
		m.Errorf("%s: the engine has %s, and the file %s", when, known, file)
	}
	if state == "" && (p.State == projectActive || p.State == projectStateTrashed) {
		state = p.State
	}
	if p.State != state || p.moving() || (p.State == projectStateTrashed) != (p.Trash != nil) {
		m.Errorf("%s: the project is %s, want %s: %s", when, p.State, state, file)
	}
	place, want := m.box(), []string{}
	if p.State == projectStateTrashed && p.Trash != nil {
		name, err := p.trashName()
		if err != nil {
			m.Errorf("%s: the name in the trash is %q", when, p.Trash.Name)
		}
		if place = m.under(name); box != 0 {
			want = []string{p.Trash.Name}
		}
	}
	if got := m.trashNames(); !slices.Equal(got, want) {
		m.Errorf("%s: the trash has %v, want %v", when, got, want)
	}
	if got := lstatInode(m.T, place); got != box && (box != 0 || p.State == projectStateTrashed) {
		m.Errorf("%s: %s is the inode %d, want %d", when, place, got, box)
	}
	if !maps.Equal(m.neighbours(), m.beside) {
		m.Errorf("%s: the neighbours changed from %v to %v", when, m.beside, m.neighbours())
	}
	return p
}

// trashNames are the names in the trash, also when there is no trash yet.
func (m *boxMove) trashNames() []string {
	m.Helper()
	entries, err := os.ReadDir(m.under(trashFolder))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		m.Fatal(err)
	}
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// wantAnswer looks at the answer of a DELETE. A sweep has none.
func (m *boxMove) wantAnswer(when string, answer *httptest.ResponseRecorder, status int, code string) {
	m.Helper()
	if answer != nil && (answer.Code != status || code != "" && !strings.Contains(answer.Body.String(), `"code":"`+code+`"`)) {
		m.Errorf("%s: the DELETE answered %d %s, want %d %s", when, answer.Code, answer.Body, status, code)
	}
}

// atMove runs do once at a point of a move or a restore.
func atMove(t *testing.T, stage string, do func()) {
	t.Helper()
	before, done := trashStep, false
	t.Cleanup(func() { trashStep = before })
	trashStep = func(at string) {
		before(at)
		if at == stage && !done {
			done = true
			do()
		}
	}
}

// boxChange is what a program or a person does in the box, or puts in its place.
// The box itself goes to the name aside then.
type boxChange struct {
	placed bool // something else, or nothing, has the name of the box after it
	do     func(m *boxMove, box string)
}

func boxChangesByHand() map[string]boxChange {
	aside := func(m *boxMove, box string) { must(m.T, os.Rename(box, m.under("aside"))) }
	return map[string]boxChange{
		"a new file": {do: func(m *boxMove, box string) { m.newFile(box) }},
		"a file replaced with the same size and time": {do: func(m *boxMove, box string) {
			work, path := filepath.Join(box, "work"), filepath.Join(box, "work", "old.txt")
			write(m.T, path+".new", "OLD")
			must(m.T, os.Rename(path+".new", path))
			must(m.T, os.Chtimes(path, clockStart, clockStart))
			must(m.T, os.Chtimes(work, clockStart, clockStart))
		}},
		"a chmod":            {do: func(m *boxMove, box string) { must(m.T, os.Chmod(filepath.Join(box, "work", "old.txt"), 0640)) }},
		"a new empty folder": {do: func(m *boxMove, box string) { must(m.T, os.Mkdir(filepath.Join(box, "work", "empty"), 0750)) }},
		"a repository":       {do: func(m *boxMove, box string) { must(m.T, os.Mkdir(filepath.Join(box, "work", ".git"), 0750)) }},
		"another folder work": {do: func(m *boxMove, box string) {
			work := filepath.Join(box, "work")
			aside(m, work)
			must(m.T, os.Mkdir(work, 0750))
			write(m.T, filepath.Join(work, "other.txt"), "other")
		}},
		"another folder in its place": {placed: true, do: func(m *boxMove, box string) {
			aside(m, box)
			must(m.T, os.Mkdir(box, 0750))
			write(m.T, filepath.Join(box, "other.txt"), "other")
		}},
		"a copy in its place": {placed: true, do: func(m *boxMove, box string) {
			aside(m, box)
			copied(m.T, m.under("aside"), box)
		}},
		"a link in its place": {placed: true, do: func(m *boxMove, box string) {
			aside(m, box)
			must(m.T, os.Symlink(m.under("aside"), box))
		}},
		"a file in its place": {placed: true, do: func(m *boxMove, box string) {
			aside(m, box)
			write(m.T, box, "other")
		}},
		"the box renamed away": {placed: true, do: aside},
	}
}

// newFile writes a file in the box that is an activity of now.
func (m *boxMove) newFile(box string) {
	m.Helper()
	path := filepath.Join(box, "work", "new.txt")
	write(m.T, path, "new")
	must(m.T, os.Chtimes(path, m.now, m.now))
}

// A change in the box until the look after the move leads to a folder that stays or comes
// back. After that it stays in the trash. Nothing is ever lost.
func TestProjectRemoveRaceChanges(t *testing.T) {
	for _, stage := range []string{"checked", "trashing", "renamed", "looked"} {
		for name, change := range boxChangesByHand() {
			t.Run(stage+", "+name, func(t *testing.T) {
				bothWishes(t, func(t *testing.T, byUser bool) { changeDuringMove(t, newBoxMove(t, byUser), stage, name, change) })
			})
		}
	}
}

func changeDuringMove(t *testing.T, m *boxMove, stage, name string, change boxChange) {
	var box uint64
	var all map[uint64]string
	atMove(t, stage, func() {
		at := m.boxNow()
		change.do(m, at)
		box, all = lstatInode(t, at), m.everything()
	})
	answer := m.start()
	if all == nil {
		t.Fatalf("the move did not come to %s", stage)
	}
	m.wantKept("after the move", all)
	if stage == "looked" {
		m.wantSettled("after the move", projectStateTrashed, box)
		m.wantAnswer("after the move", answer, 200, "")
		return
	}
	m.wantSettled("after the move", projectActive, box)
	code, told := "folder_changed", heldChanged
	switch gone := name == "the box renamed away"; {
	case stage == "checked" && (change.placed || name == "another folder work"):
		code, told = "folder_replaced", heldReplaced
	case gone && stage == "trashing":
		code, told = "not_ready", heldNotMoved
	case gone: // the design has no word for it, but the project did not go
		if answer != nil && answer.Code == 200 {
			t.Errorf("the DELETE answered 200 as if the project was in the trash, and it is active: %s", answer.Body)
		}
		return
	}
	if m.wantAnswer("after the move", answer, 409, code); answer == nil && m.told() != told {
		t.Errorf("the events say %q, want %q", m.told(), told)
	}
}

// Something has the old name when the box must go back: the box stays in the trash for a
// decision, and both are whole. A Restore works when the name is free again.
func TestProjectRemoveRaceNameTaken(t *testing.T) {
	takes := map[string]func(m *boxMove){
		"a folder": func(m *boxMove) {
			m.folder("shop")
			write(m.T, filepath.Join(m.box(), "mine.txt"), "mine")
		},
		"an empty folder": func(m *boxMove) { m.folder("shop") },
		"a link":          func(m *boxMove) { must(m.T, os.Symlink("nowhere", m.box())) },
		"a file":          func(m *boxMove) { write(m.T, m.box(), "mine") },
	}
	for _, points := range [][2]string{{"trashing", "renamed"}, {"renamed", "renamed"}, {"renamed", "looked"}, {"", "renamed"}, {"", "looked"}} {
		for name, take := range takes {
			t.Run(fmt.Sprintf("changed at %q, %s at %s", points[0], name, points[1]), func(t *testing.T) {
				bothWishes(t, func(t *testing.T, byUser bool) {
					nameTakenDuringMove(t, newBoxMove(t, byUser), points[0], points[1], take)
				})
			})
		}
	}
}

func nameTakenDuringMove(t *testing.T, m *boxMove, changed, taken string, take func(m *boxMove)) {
	var all map[uint64]string
	box := lstatInode(t, m.box())
	if changed != "" {
		atMove(t, changed, func() { m.newFile(m.boxNow()) })
	}
	atMove(t, taken, func() { take(m); all = m.everything() })
	answer := m.start()
	p := m.wantSettled("after the move", projectStateTrashed, box)
	if m.wantKept("after the move", all); p.Trash.Stays != (changed != "") {
		t.Fatalf("it waits for a decision: %t", p.Trash.Stays)
	}
	if changed == "" {
		m.wantAnswer("after the move", answer, 200, "")
		return
	}
	if m.wantAnswer("after the move", answer, 409, "not_ready"); answer == nil && m.told() != heldNameTaken {
		t.Errorf("the events say %q", m.told())
	}
	m.now = m.now.Add(time.Hour)
	m.e.sweepProjects(m.now)
	if p = m.wantSettled("after another sweep", projectStateTrashed, box); !p.Trash.Stays {
		t.Error("the next sweep ended the wait for a decision")
	}
	wantProjectsCode(t, m.does("restore"), 409, "folder_taken")
	m.wantSettled("after a Restore that was refused", projectStateTrashed, box)
	m.wantKept("after a Restore that was refused", all)
	must(t, os.Rename(m.box(), m.under("taken")))
	addedProject(t, m.does("restore"), 200)
	m.wantSettled("after the Restore", projectActive, box)
	m.wantKept("after the Restore", all)
}

// A request that adds a user of the project beside the move of its folder: one of them
// wins, and never both or none.
func TestProjectRemoveRace(t *testing.T) {
	const rounds = 16
	for name, commit := range commitsBesideRemoval() {
		for _, inside := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, the move begins inside the request %t", name, inside), func(t *testing.T) {
				bothWishes(t, func(t *testing.T, byUser bool) {
					moves := 0
					for round := range rounds {
						t.Run(fmt.Sprint(round), func(t *testing.T) {
							if commitBesideMove(t, newBoxMove(t, byUser), commit, inside, round) {
								moves++
							}
						})
					}
					t.Logf("the move won %d of %d rounds", moves, rounds)
				})
			})
		}
	}
}

// commitBesideMove is one round, and says whether the move won. Inside, the move makes its
// check when the request has looked at the project. Else both go on together when the move
// has made its check and the request its look. One of them reads something first, more in
// later rounds, so that not always the same one wins.
func commitBesideMove(t *testing.T, m *boxMove, commit commitBesideRemoval, inside bool, round int) bool {
	given, box, all := commit.set(t, m.e), lstatInode(t, m.box()), m.everything()
	begin, ended := make(chan struct{}), make(chan *httptest.ResponseRecorder, 1)
	reads := func(times int) {
		for range times {
			send(m.e, "GET", "/api/projects", "", nil)
		}
	}
	var added *httptest.ResponseRecorder
	if inside {
		hookOnce(t, commit.hook, func() { close(begin); reads(round) })
		go func() { <-begin; ended <- m.start() }()
		added = commit.do(t, m.e, given)
	} else {
		looked := make(chan struct{})
		atMove(t, "checked", func() {
			close(begin)
			select {
			case <-looked:
			case <-time.After(10 * time.Second):
				t.Error("the request did not come to its look")
			}
			reads(round % 2 * round / 4)
		})
		hookOnce(t, commit.hook, func() { close(looked); reads((round + 1) % 2 * round / 2) })
		go func() { ended <- m.start() }()
		<-begin
		added = commit.do(t, m.e, given)
	}
	answer, committed := <-ended, commit.committed(t, m.e)
	m.wantKept("after the round", all)
	if committed {
		m.wantSettled("the user won", projectActive, box)
		if m.wantAnswer("the user won", answer, 409, "project_in_use"); added.Code != 200 && added.Code != 201 {
			t.Errorf("a request that was committed answered %d %s", added.Code, added.Body)
		}
		return false
	}
	m.wantSettled("the move won", projectStateTrashed, box)
	m.wantAnswer("the move won", answer, 200, "")
	wantProjectsCode(t, added, 409, "not_ready")
	return true
}

// runsInShop starts a run with a step in the project that nothing launches.
func (m *boxMove) runsInShop() *run {
	m.Helper()
	_, options, _ := parseMarkdown([]byte(inShop))
	return waitingRun(m.T, m.e, prompt{Name: "1a-work.md", Chain: "a", Raw: []byte(inShop), Options: options})
}

// What comes between the check and the move counts, and the folder stays.
func TestProjectRemoveRaceBetween(t *testing.T) {
	starts := func(m *boxMove) { must(m.T, m.e.projectStarts(m.listed())) }
	for name, row := range map[string]struct {
		do    func(m *boxMove)
		sweep bool // only a sweep asks for it: a step has always a run, which a DELETE finds
		state string
		code  string
		more  int
	}{
		"a run":        {do: func(m *boxMove) { m.runsInShop() }, state: projectActive, more: 409, code: "project_in_use"},
		"a step":       {do: func(m *boxMove) { m.runsInShop(); starts(m) }, state: projectActive, more: 409, code: "project_in_use"},
		"only a start": {do: starts, sweep: true, state: projectActive},
		"an edit": {do: func(m *boxMove) {
			m.put(map[string]any{"temporary": map[string]int{"days": 7}, "description": "More"})
		}, state: projectActive, more: 412, code: "revision_changed"},
		"a Keep": {do: func(m *boxMove) { addedProject(m.T, m.does("keep"), 200) }, state: projectActive, more: 412, code: "revision_changed"},
		"a plain removal": {do: func(m *boxMove) {
			if response := deleteProject(m.T, m.e, "shop", "{}"); response.Code != 200 {
				m.Errorf("the removal: %d %s", response.Code, response.Body)
			}
		}, state: projectStateRemoved, more: 409, code: "not_ready"},
	} {
		t.Run(name, func(t *testing.T) {
			bothWishes(t, func(t *testing.T, byUser bool) {
				if byUser && row.sweep {
					return
				}
				m := newBoxMove(t, byUser)
				box, all, reached := lstatInode(t, m.box()), m.everything(), false
				atMove(t, "checked", func() { reached = true; row.do(m) })
				answer := m.start()
				if m.wantSettled("after the move", row.state, box); !reached {
					t.Error("the move did not begin")
				}
				m.wantAnswer("after the move", answer, row.more, row.code)
				m.wantKept("after the move", all)
			})
		})
	}
}

// From the begin of the move nobody can use, change, keep, remove or restore the project.
func TestProjectRemoveRaceDuring(t *testing.T) {
	for _, stage := range []string{"trashing", "renamed", "looked"} {
		t.Run(stage, func(t *testing.T) {
			bothWishes(t, func(t *testing.T, byUser bool) {
				m := newBoxMove(t, byUser)
				box, all, reached := lstatInode(t, m.box()), m.everything(), false
				atMove(t, stage, func() {
					reached = true
					begun := projectsFile(t, m.s)
					if err := m.e.projectStarts(m.listed()); err == nil {
						t.Error("a step began")
					}
					edit := changeBody("Shop", filepath.Join(m.box(), "work"), map[string]any{"description": "More"})
					wantProjectsCode(t, putProject(t, m.e, "shop", edit), 409, "not_ready")
					wantProjectsCode(t, deleteProject(t, m.e, "shop", "{}"), 409, "not_ready")
					wantProjectsCode(t, deleteProject(t, m.e, "shop", `{"files":"trash"}`), 409, "not_ready")
					for _, action := range []string{"keep", "restore"} {
						wantProjectsCode(t, m.does(action), 409, "not_ready")
					}
					if added := queueCall(t, m.e, "POST", "/api/queue", queueUpload("cart.md", inShop, `"new_chain":true`)); added.Code < 400 {
						t.Errorf("a prompt was added: %d %s", added.Code, added.Body)
					}
					if projectsFile(t, m.s) != begun {
						t.Errorf("a request changed the list to %s", projectsFile(t, m.s))
					}
				})
				answer := m.start()
				m.wantSettled("after the move", projectStateTrashed, box)
				m.wantAnswer("after the move", answer, 200, "")
				if m.wantKept("after the move", all); !reached {
					t.Error("the move did not come there")
				}
			})
		})
	}
}

// Two moves at once: one wins, the other gets a refusal, and the box is in one place.
func TestProjectRemoveRaceTwo(t *testing.T) {
	const rounds = 8
	for round := range rounds {
		t.Run(fmt.Sprintf("two DELETE %d", round), func(t *testing.T) {
			m := newBoxMove(t, true)
			box, all := lstatInode(t, m.box()), m.everything()
			bothChecked(t)
			first, second := twoAtOnce(m.start, m.start)
			if first.Code != 200 {
				first, second = second, first
			}
			if first.Code != 200 || second.Code != 409 && second.Code != 412 || len(m.got.named("project.trashed")) != 1 {
				t.Errorf("they answered %d %s and %d %s", first.Code, first.Body, second.Code, second.Body)
			}
			m.wantSettled("after both", projectStateTrashed, box)
			m.wantKept("after both", all)
		})
		t.Run(fmt.Sprintf("a DELETE beside a sweep %d", round), func(t *testing.T) {
			m := newBoxMove(t, false)
			box, all := lstatInode(t, m.box()), m.everything()
			bothChecked(t)
			user := *m
			user.byUser = true
			answer, _ := twoAtOnce(user.start, m.start)
			p := m.wantSettled("after both", projectStateTrashed, box)
			if won := answer.Code == 200; won != (p.Trash.Why == trashUser) || !won && answer.Code != 409 && answer.Code != 412 || len(m.got.named("project.trashed")) != 1 {
				t.Errorf("the DELETE answered %d %s, and the trash says %q", answer.Code, answer.Body, p.Trash.Why)
			}
			m.wantKept("after both", all)
		})
	}
}

// bothChecked lets two moves go on only when both have made their check.
func bothChecked(t *testing.T) {
	t.Helper()
	before := trashStep
	t.Cleanup(func() { trashStep = before })
	var both sync.WaitGroup
	both.Add(2)
	trashStep = func(stage string) {
		if stage == "checked" {
			both.Done()
			both.Wait()
		}
	}
}

func twoAtOnce(one, other func() *httptest.ResponseRecorder) (first, second *httptest.ResponseRecorder) {
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- other() }()
	first = one()
	return first, <-done
}

// A Restore beside another one or beside a sweep: the box is in one place.
func TestProjectRemoveRaceRestore(t *testing.T) {
	trashed := func(t *testing.T) (m *boxMove, box uint64, all map[uint64]string, restore func() *httptest.ResponseRecorder) {
		m = newBoxMove(t, true)
		box, all = lstatInode(t, m.box()), m.everything()
		m.wantAnswer("before", m.start(), 200, "")
		tag := projectTagOf(t, m.e, "shop")
		return m, box, all, func() *httptest.ResponseRecorder {
			return send(m.e, "POST", "/api/projects/shop/restore", "{}", ifMatch(tag))
		}
	}
	for round := range 8 {
		t.Run(fmt.Sprintf("two Restores %d", round), func(t *testing.T) {
			m, box, all, restore := trashed(t)
			first, second := twoAtOnce(restore, restore)
			if first.Code != 200 {
				first, second = second, first
			}
			if addedProject(t, first, 200); len(m.got.named("project.restored")) != 1 {
				t.Error("it was restored twice")
			}
			wantProjectsCode(t, second, 409, "not_ready")
			m.wantSettled("after both", projectActive, box)
			m.wantKept("after both", all)
		})
		t.Run(fmt.Sprintf("a sweep %d", round), func(t *testing.T) {
			m, box, all, restore := trashed(t)
			swept := make(chan struct{})
			atMove(t, []string{"restoring", "returned"}[round%2], func() {
				go func() { defer close(swept); m.e.sweepProjects(m.now) }()
			})
			addedProject(t, restore(), 200)
			<-swept
			m.wantSettled("after both", projectActive, box)
			m.wantKept("after both", all)
		})
		// The sweep ends a restore that was cut short, and the user presses Restore again.
		t.Run(fmt.Sprintf("a sweep that ends a restore %d", round), func(t *testing.T) {
			m, box, all, restore := trashed(t)
			if !m.stopsAt("restoring", func() { restore() }) {
				t.Fatal("the restore did not begin")
			}
			answer, _ := twoAtOnce(restore, func() *httptest.ResponseRecorder { m.e.sweepProjects(m.now); return nil })
			state := projectActive
			if answer.Code != 200 {
				wantProjectsCode(t, answer, 409, "not_ready")
				state = projectStateTrashed
			}
			m.wantSettled("after both", state, box)
			m.wantKept("after both", all)
		})
	}
}
