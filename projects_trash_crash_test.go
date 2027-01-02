package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var (
	trashStages   = []string{"checked", "trashing", "renamed", "looked", "back", "trashed"}
	restoreStages = []string{"restoring", "returned", "restored"}
)

// moveStop is the panic that ends the work at a point, as the end of the process does.
type moveStop string

// stopsAt runs do until the move or the restore comes to this point, and says whether it
// did. Nothing after the point happens.
func (m *boxMove) stopsAt(stage string, do func()) (reached bool) {
	m.Helper()
	before := trashStep
	defer func() {
		trashStep = before
		if stopped := recover(); stopped != nil {
			if stopped != moveStop(stage) {
				panic(stopped)
			}
			reached = true
		}
	}()
	trashStep = func(at string) {
		if before(at); at == stage {
			panic(moveStop(stage))
		}
	}
	do()
	return false
}

// stopped ends the engine, so that another one can begin.
func (m *boxMove) stopped() {
	m.Helper()
	if r := m.e.recurring; r != nil && r.lock == nil { // else the scans close it when they end
		_ = r.folder.Close()
	}
	m.e.close()
}

// again starts the service, which is ready to move, and runs the sweep of the next hour.
func (m *boxMove) again() {
	m.Helper()
	m.stopped()
	m.e = servedSchedules(m.T, m.s).e
	m.e.finishProjects()
	m.nextSweep()
}

func (m *boxMove) nextSweep() {
	m.now = m.now.Add(time.Hour)
	m.e.sweepProjects(m.now)
}

// entryNow is the project in the file without its clock and the count of its days in the
// trash, which each sweep may change.
func (m *boxMove) entryNow() string {
	m.Helper()
	p := uncounted(savedProject(m.T, m.s, "shop"))
	p.Clock = nil
	b, err := json.Marshal(p)
	must(m.T, err)
	return string(b)
}

// wantCalm fails when another start and its sweep change anything.
func (m *boxMove) wantCalm() {
	m.Helper()
	entry, tree := m.entryNow(), exactTree(m.T, m.under())
	if m.again(); m.entryNow() != entry || !maps.Equal(exactTree(m.T, m.under()), tree) {
		m.Errorf("another start changed %s to %s, and the folders from %v to %v", entry, m.entryNow(), tree, exactTree(m.T, m.under()))
	}
}

// boxOff is what happens to the box while the service is off.
type boxOff struct {
	name                    string
	changed, taken, removed bool
	unmarked                bool // the mark is gone for the first start, and then it is back
}

var boxOffs = []boxOff{
	{name: "nothing"}, {name: "a file changed", changed: true}, {name: "the old name taken", taken: true},
	{name: "a file changed and the old name taken", changed: true, taken: true},
	{name: "the box removed by hand", removed: true}, {name: "the mark gone", unmarked: true},
}

// happens does it, and returns the inode of the box where the service can find it, or 0,
// and whether it is in the trash.
func (off boxOff) happens(m *boxMove) (box uint64, inTrash bool) {
	m.Helper()
	at := m.boxNow()
	box, inTrash = lstatInode(m.T, at), at != m.box()
	if off.changed {
		m.newFile(at)
	}
	if off.taken {
		if !inTrash { // somebody put another folder in its place
			must(m.T, os.Rename(at, m.under("aside")))
		}
		m.folder("shop")
		write(m.T, filepath.Join(m.box(), "mine.txt"), "mine")
		if !inTrash {
			box = lstatInode(m.T, m.box())
		}
	}
	if off.removed {
		must(m.T, os.RemoveAll(at))
		box = 0
	}
	return box, inTrash
}

// withoutMark starts the service while the projects folder has no mark: nothing moves and
// the state stays.
func (m *boxMove) withoutMark() {
	m.Helper()
	mark, away := m.under(projectsMark), filepath.Join(filepath.Dir(m.under()), "mark-away")
	must(m.T, os.Rename(mark, away))
	entry, all := m.entryNow(), exactTree(m.T, m.under())
	if m.again(); m.entryNow() != entry {
		m.Errorf("without the mark the project became %s, it was %s", m.entryNow(), entry)
	}
	if !maps.Equal(exactTree(m.T, m.under()), all) {
		m.Errorf("without the mark the folders changed from %v to %v", all, exactTree(m.T, m.under()))
	}
	must(m.T, os.Rename(away, mark))
}

// afterStop lets it happen while the service is off, starts again and looks at the end.
// Then another start changes nothing.
func (m *boxMove) afterStop(off boxOff, want func(inTrash bool) (state string, stays bool)) {
	m.Helper()
	box, inTrash := off.happens(m)
	all := m.everything()
	if off.unmarked {
		m.withoutMark()
	}
	m.again()
	state, stays := want(inTrash)
	if state == projectStateTrashed && !inTrash && off.taken { // what is at the old name is not the box
		box = 0
	}
	if p := m.wantSettled("after the start", state, box); p.Trash != nil && p.Trash.Stays != stays {
		m.Errorf("it waits for a decision: %t, want %t", p.Trash.Stays, stays)
	}
	m.wantKept("after the start", all)
	m.wantCalm()
	m.wantSettled("after another start", state, box)
	m.wantKept("after another start", all)
}

// stopMove moves the box until this point. The way back needs a change after the rename.
func (m *boxMove) stopMove(stage string) {
	m.Helper()
	if stage == "back" {
		atMove(m.T, "renamed", func() { m.newFile(m.boxNow()) })
	}
	if !m.stopsAt(stage, func() { m.start() }) {
		m.Fatalf("the move did not come to %s", stage)
	}
}

// endOfTrash is how a move ends that was stopped at this point. A time that is over
// makes the sweep begin again when the move did not happen.
func (off boxOff) endOfTrash(byUser bool, stage string, inTrash bool) (state string, stays bool) {
	switch {
	case stage == "trashed":
		return projectStateTrashed, false
	case inTrash && off.changed:
		return map[bool]string{true: projectStateTrashed, false: projectActive}[off.taken], true
	case inTrash && !off.removed:
		return projectStateTrashed, false
	case !inTrash && !byUser && stage != "back" && !off.changed && !off.taken && !off.removed:
		return projectStateTrashed, false
	}
	return projectActive, false
}

// A stop at every point of the move, and something that happens while the service is off:
// after the next sweep the state and the place of the box agree.
func TestProjectCrashTrash(t *testing.T) {
	for _, stage := range trashStages {
		for _, off := range boxOffs {
			t.Run(stage+", "+off.name, func(t *testing.T) {
				bothWishes(t, func(t *testing.T, byUser bool) {
					m := newBoxMove(t, byUser)
					m.stopMove(stage)
					m.afterStop(off, func(inTrash bool) (string, bool) { return off.endOfTrash(byUser, stage, inTrash) })
				})
			})
		}
	}
}

// A second stop while the first start ends the move.
func TestProjectCrashTrashTwice(t *testing.T) {
	type stops struct {
		first   string
		changed bool
		second  []string
		sweep   bool // only when the time is over, because else the move does not begin again
	}
	for _, c := range []stops{
		{first: "renamed", second: []string{"looked", "trashed"}},
		{first: "renamed", changed: true, second: []string{"looked", "back"}},
		{first: "looked", second: []string{"looked", "trashed"}},
		{first: "looked", changed: true, second: []string{"looked", "back"}},
		{first: "trashing", second: []string{"checked", "trashing", "renamed", "looked", "trashed"}, sweep: true},
	} {
		for _, second := range c.second {
			t.Run(fmt.Sprintf("%s, changed %t, then %s", c.first, c.changed, second), func(t *testing.T) {
				bothWishes(t, func(t *testing.T, byUser bool) {
					if byUser && c.sweep {
						return
					}
					m, off := newBoxMove(t, byUser), boxOff{changed: c.changed}
					m.stopMove(c.first)
					box, _ := off.happens(m)
					all := m.everything()
					if !m.stopsAt(second, m.again) {
						t.Fatalf("the start did not come to %s", second)
					}
					m.wantKept("after the second stop", all)
					m.again()
					state := projectStateTrashed
					if c.changed {
						state = projectActive
					}
					m.wantSettled("after the third start", state, box)
					m.wantKept("after the third start", all)
					m.wantCalm()
				})
			})
		}
	}
}

// A stop at every point of a restore.
func TestProjectCrashRestore(t *testing.T) {
	for _, stage := range restoreStages {
		for _, off := range boxOffs {
			t.Run(stage+", "+off.name, func(t *testing.T) {
				bothWishes(t, func(t *testing.T, byUser bool) {
					m := newBoxMove(t, byUser)
					m.start()
					m.now = m.now.Add(time.Hour)
					if !m.stopsAt(stage, func() { m.does("restore") }) {
						t.Fatalf("the restore did not come to %s", stage)
					}
					m.afterStop(off, func(bool) (string, bool) {
						if stage == "restoring" || stage == "returned" && (off.taken || off.removed) {
							return projectStateTrashed, false
						}
						return projectActive, false
					})
					if stage == "restoring" && off.name == "nothing" {
						box := lstatInode(t, m.boxNow())
						addedProject(t, m.does("restore"), 200)
						m.wantSettled("after another Restore", projectActive, box)
					}
				})
			})
		}
	}
	t.Run("returned, then restored", func(t *testing.T) {
		m := newBoxMove(t, false)
		box, all := lstatInode(t, m.box()), m.everything()
		m.start()
		if !m.stopsAt("returned", func() { m.does("restore") }) || !m.stopsAt("restored", m.again) {
			t.Fatal("the restore or the start did not come there")
		}
		m.again()
		m.wantSettled("after the third start", projectActive, box)
		m.wantKept("after the third start", all)
		m.wantCalm()
	})
}

// cutShort stops a move, or a restore after a whole move, at this point.
func (m *boxMove) cutShort(stage string) {
	m.Helper()
	if stage != "restoring" && stage != "returned" {
		m.stopMove(stage)
		return
	}
	m.start()
	if !m.stopsAt(stage, func() { m.does("restore") }) {
		m.Fatalf("the restore did not come to %s", stage)
	}
}

// Without the schedules, and in run-now, nothing moves and the list stays as it is. The
// next start of the service that has them ends the move.
func TestProjectCrashTrashNotReady(t *testing.T) {
	for stage, state := range map[string]string{
		"trashing": projectActive, "renamed": projectStateTrashed, "looked": projectStateTrashed,
		"restoring": projectStateTrashed, "returned": projectActive,
	} {
		t.Run(stage, func(t *testing.T) {
			m := newBoxMove(t, true)
			writeSchedule(t, m.e.recurring.root, "nightly", filesFor(settingsJSON("Nightly", true, farInterval), "Work"))
			scanned(m.e)
			m.cutShort(stage)
			box, schedules := lstatInode(t, m.boxNow()), m.e.recurring.root
			file, tree := projectsFile(t, m.s), exactTree(t, m.under())
			same := func(when string) {
				if projectsFile(t, m.s) != file || !maps.Equal(exactTree(t, m.under()), tree) {
					t.Errorf("%s changed the list to %s, or the folders to %v", when, projectsFile(t, m.s), exactTree(t, m.under()))
				}
			}
			m.stopped()
			m.e = idleEngine(t, m.s)
			m.e.mode = "serve"
			m.e.finishProjects()
			m.nextSweep()
			same("a start before the schedules")
			m.stopped()
			must(t, os.Rename(schedules, schedules+"-away"))
			m.e = idleEngine(t, m.s)
			m.e.mode = "serve"
			m.e.finishProjects()
			must(t, m.e.startRecurring())
			m.nextSweep()
			same("a start with the schedules away")
			m.stopped()
			prompts(t, m.s, map[string]string{"1a-work.md": "Work"})
			captureOutput(t, func() { must(t, runNow(context.Background(), m.s)) })
			same("run-now")
			must(t, os.RemoveAll(schedules))
			must(t, os.Rename(schedules+"-away", schedules))
			m.again()
			m.wantSettled("after a whole start", state, box)
		})
	}
}

// The service is told to stop at a point, and the move goes on in the program: from then
// on nothing moves, and the next start ends it. Before a rename there are more rounds,
// because a stop that is seen late lets only some of them through.
func TestProjectCrashTrashStopping(t *testing.T) {
	for stage, rounds := range map[string]int{"checked": 1, "trashing": 4, "renamed": 1, "looked": 1, "restoring": 4, "returned": 1} {
		for round := range rounds {
			t.Run(fmt.Sprintf("%s %d", stage, round), func(t *testing.T) {
				bothWishes(t, func(t *testing.T, byUser bool) { stoppingDuringMove(t, newBoxMove(t, byUser), stage) })
			})
		}
	}
}

func stoppingDuringMove(t *testing.T, m *boxMove, stage string) {
	box, all, act := lstatInode(t, m.box()), m.everything(), m.start
	if stage == "restoring" || stage == "returned" {
		m.start()
		act = func() *httptest.ResponseRecorder { return m.does("restore") }
	}
	var at string
	atMove(t, stage, func() { close(m.e.stop); at = m.boxNow() })
	if answer := act(); answer != nil && answer.Code == 200 {
		t.Errorf("it answered 200 after the stop: %s", answer.Body)
	}
	if now := m.boxNow(); at == "" || now != at {
		t.Errorf("after the stop the box moved from %q to %s", at, now)
	}
	m.e.stop = make(chan struct{}) // for the end of this engine
	m.again()
	m.wantSettled("after the start", "", box)
	m.wantKept("after the start", all)
	m.wantCalm()
}

// savesFail makes the save with this number fail, and says at the end whether there was
// one. late: the file was replaced before the error.
func savesFail(t *testing.T, number int, late bool) (failed func() bool) {
	t.Helper()
	works, saves := writeProjects, 0
	t.Cleanup(func() { writeProjects = works })
	writeProjects = func(s *settings, disk projectsDisk) error {
		if saves++; saves != number {
			return works(s, disk)
		}
		if late {
			must(t, works(s, disk))
		}
		return errors.New("disk full")
	}
	return func() bool { writeProjects = works; return saves >= number }
}

// A save that fails at each save of a move and of a restore: the files are whole, nothing
// more moves, and the next start ends it.
func TestProjectCrashTrashSaves(t *testing.T) {
	change := func(m *boxMove) { atMove(m.T, "renamed", func() { m.newFile(m.boxNow()) }) }
	for name, c := range map[string]struct {
		set     func(m *boxMove)
		restore bool
		saves   int // of a sweep; a DELETE does not save a clock
	}{
		"a move":     {set: func(*boxMove) {}, saves: 3},
		"a way back": {set: change, saves: 4},
		"a decision": {set: func(m *boxMove) { change(m); atMove(m.T, "looked", func() { m.folder("shop") }) }, saves: 4},
		"a restore":  {set: func(*boxMove) {}, restore: true, saves: 2},
	} {
		for number := 1; number <= c.saves; number++ {
			for _, late := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s, save %d, written %t", name, number, late), func(t *testing.T) {
					bothWishes(t, func(t *testing.T, byUser bool) {
						m := newBoxMove(t, byUser)
						box, act := lstatInode(t, m.box()), m.start
						if c.restore {
							m.start()
							act = func() *httptest.ResponseRecorder { return m.does("restore") }
						}
						quiet := trashStep
						c.set(m)
						failed := savesFail(t, number, late)
						answer := act()
						trashStep = quiet // a point that it did not come to must not change a later move
						if !failed() {
							if !byUser || c.restore || number <= 2 {
								t.Fatal("there was no such save")
							}
							return
						}
						if answer != nil && answer.Code == 200 {
							t.Errorf("it answered 200: %s", answer.Body)
						}
						if answer != nil && number == 1 {
							m.wantAnswer("after the first save failed", answer, 503, "projects_unavailable")
						}
						all, tree := m.everything(), exactTree(t, m.under())
						if lstatInode(t, m.boxOnDisk()) != box {
							t.Errorf("the box is not where the file says: %v", tree)
						}
						if m.nextSweep(); !maps.Equal(exactTree(t, m.under()), tree) {
							t.Error("after the failure something moved")
						}
						m.again()
						m.wantSettled("after the start", "", box)
						m.wantKept("after the start", all)
						m.wantCalm()
					})
				})
			}
		}
	}
}

// boxOnDisk is the one place of the box that the file allows: the trash when something
// has the name there, else the old name.
func (m *boxMove) boxOnDisk() string {
	m.Helper()
	if p := savedProject(m.T, m.s, "shop"); p.Trash != nil {
		if path := m.under(trashFolder, p.Trash.Name); lstatInode(m.T, path) != 0 {
			return path
		}
	}
	return m.box()
}

// A name in the trash that was edited by hand leads nowhere, and the right one ends the
// move.
func TestProjectCrashTrashNames(t *testing.T) {
	for _, name := range []string{"../docs", "../shop", "x", "", "docs", "docs-0123456789abcdef", "shop-0123456789abcdef/../../docs"} {
		for stage, state := range map[string]string{
			"trashing": projectActive, "renamed": projectStateTrashed, "trashed": projectStateTrashed,
			"restoring": projectStateTrashed, "returned": projectActive,
		} {
			t.Run(fmt.Sprintf("%q at %s", name, stage), func(t *testing.T) {
				m := newBoxMove(t, true)
				m.cutShort(stage)
				box := lstatInode(t, m.boxNow())
				for _, other := range []string{"x", "docs-0123456789abcdef"} {
					m.folder(trashFolder, other, "work")
				}
				m.stopped()
				right := m.named(name)
				entry, tree := m.entryNow(), exactTree(t, m.under())
				m.again()
				m.nextSweep()
				if response := m.does("restore"); response.Code != 409 {
					t.Errorf("a Restore answered %d %s", response.Code, response.Body)
				}
				projectsList(t, m.e)
				if m.entryNow() != entry || !maps.Equal(exactTree(t, m.under()), tree) {
					t.Errorf("the project became %s, or the folders %v", m.entryNow(), exactTree(t, m.under()))
				}
				m.stopped()
				m.named(right)
				for _, other := range []string{"x", "docs-0123456789abcdef"} {
					must(t, os.RemoveAll(m.under(trashFolder, other)))
				}
				m.again()
				m.wantSettled("with the right name", state, box)
			})
		}
	}
}

// named writes another name in the trash into the file, and returns the one before.
func (m *boxMove) named(name string) (before string) {
	m.Helper()
	disk, err := readProjects(m.s)
	must(m.T, err)
	for i, p := range disk.Projects {
		if p.ID == "shop" {
			trash := *p.Trash
			before, trash.Name = trash.Name, name
			disk.Projects[i].Trash = &trash
		}
	}
	must(m.T, saveProjects(m.s, disk))
	return before
}
