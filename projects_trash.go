package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The move of the folder of a project to the folder .trash in the projects folder.
// The state is saved before the move, and the folder is checked again after it. So
// after a stop at any point the next sweep looks where the folder is and ends the
// move. Every doubt leads to a folder that stays, goes back or waits. Nothing is
// deleted here: projects_delete.go does it after the days in the trash.

const (
	trashFolder  = ".trash"
	trashExpired = "expired" // the time of a temporary project was over
	trashUser    = "user"
)

// trashRandom is the end of the name of a folder in the trash.
var trashRandom = regexp.MustCompile(`^[0-9a-f]{16}$`)

var (
	errMovePending = errors.New("the move of the folder of a project has not ended")
	errTrashName   = errors.New("the name of the folder in the trash is not one that NightAgent gives")
	errTrashOther  = errors.New("the name " + trashFolder + " in the projects folder is not a folder")
	errNoTrash     = errors.New("the folder " + trashFolder + " in the projects folder cannot be used")
	errNameTaken   = errors.New("something else has the name that the folder is to get")
	errGoneAfter   = errors.New("the folder was not in the trash after the move, so somebody took it away")
	errPrintOther  = errors.New("something in the folder changed while it was moved")
)

// trashStep is a test hook: a move, a restore or a deletion is at this point. The caller
// holds no lock but projectMoves, and at "checked" and "due" none.
var trashStep = func(stage string) {}

// moveError is why a move that began could not be ended. The state stays as it was
// saved, and the next sweep ends the move.
type moveError struct {
	stage string // look, back, sync, save, root or delete
	error
}

func (e *moveError) Unwrap() []error { return []error{errMovePending, e.error} }

// trashWish is why a folder is to go, and what the slow look at it found.
type trashWish struct {
	why   string
	check projectCheck
	// still says whether the wish counts. It is asked in the hold of e.mu that saves
	// the begin of the move.
	still func(p project, s *settings) error
}

// trashName is the name of the folder in the trash, below the projects folder. The
// file can be edited by hand, so only a name that NightAgent gives counts.
func (p project) trashName() (string, error) {
	if p.Trash == nil {
		return "", errTrashName
	}
	random, own := strings.CutPrefix(p.Trash.Name, p.ID+"-")
	if !own || !trashRandom.MatchString(random) {
		return "", errTrashName
	}
	return filepath.Join(trashFolder, p.Trash.Name), nil
}

// trashPath is the full path of the folder in the trash, for a person.
func (p project) trashPath() string {
	path := filepath.Join(filepath.Dir(filepath.Dir(p.Path)), trashFolder)
	if name, err := p.trashName(); err == nil {
		return filepath.Join(path, filepath.Base(name))
	}
	return path
}

// moving says that a move to the trash or a restore began and has not ended.
func (p project) moving() bool {
	return p.State == projectTrashing || p.State == projectStateTrashed && p.Trash != nil && p.Trash.Restoring
}

// sameBox says that both entries are for the same folder that NightAgent made.
func sameBox(a, b project) bool {
	return a.ID == b.ID && a.Path == b.Path && a.Box != nil && b.Box != nil && *a.Box == *b.Box
}

// trashProject moves the folder of a project to the trash, or returns what holds it.
// An error is errMovePending, or why the wish does not count any more. The caller
// holds no lock.
func (e *engine) trashProject(p project, wish trashWish, clock func() time.Time) (project, []projectHold, error) {
	if len(wish.check.holds) > 0 {
		return p, wish.check.holds, nil
	}
	trashStep("checked")
	e.projectMoves.Lock()
	defer e.projectMoves.Unlock()
	active, err := e.stillActive(p)
	if err != nil {
		return p, nil, err
	}
	if !active { // another move ended while this one waited
		return p, nil, errProjectChanged
	}
	root, hold := e.openForTrash(p)
	if hold != nil {
		return p, []projectHold{*hold}, nil
	}
	defer func() { _ = root.Close() }()
	begun, holds, err := e.beginTrash(p, wish, clock)
	if len(holds) > 0 || err != nil {
		return p, holds, err
	}
	trashStep("trashing")
	failed := e.moveBox(root, begun, begun.ID, filepath.Join(trashFolder, begun.Trash.Name))
	if failed == nil {
		failed = fmt.Errorf("%w: %s", errGoneAfter, begun.trashPath()) // it counts only when the box is not in the trash
	}
	trashStep("renamed")
	return e.endTrash(root, begun, clock, failed)
}

// stillActive says whether the list has the project as active, with the same folder.
func (e *engine) stillActive(p project) (bool, error) {
	disk, err := e.projectsNow()
	return slices.ContainsFunc(disk.Projects, func(q project) bool { return sameBox(q, p) && q.State == projectActive }), err
}

// projectRoot opens the projects folder when it has the mark of the list and the
// folder of the project belongs in it.
func (e *engine) projectRoot(p project) (*os.Root, error) {
	disk, err := e.projectsNow()
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	root, err := e.markedRoot(s, disk)
	if err != nil {
		return nil, err
	}
	if p.Path != filepath.Join(root.Name(), p.ID, boxWork) {
		_ = root.Close()
		return nil, errBoxElsewhere
	}
	return root, nil
}

// rootHold is what holds a project when projectRoot gave this error.
func rootHold(err error) projectHold {
	switch {
	case errors.Is(err, context.Canceled):
		return projectHold{heldUnknown, err}
	case errors.Is(err, errBoxElsewhere):
		return projectHold{heldReplaced, err}
	}
	return projectHold{heldMark, err}
}

// openForTrash opens the projects folder when the box in it is ours and the trash is
// there. Else it says what holds the project.
func (e *engine) openForTrash(p project) (*os.Root, *projectHold) {
	root, err := e.projectRoot(p)
	if err != nil {
		hold := rootHold(err)
		return nil, &hold
	}
	err = e.inMeasureTime(p.Path, func(context.Context) error {
		if err := madeIn(root, p.ID, p.Box); err != nil {
			return err
		}
		return makeTrashFolder(root)
	})
	if err == nil {
		return root, nil
	}
	_ = root.Close()
	switch {
	case errors.Is(err, context.Canceled):
		return nil, &projectHold{heldUnknown, err}
	case errors.Is(err, errNoTrash):
		return nil, &projectHold{heldNotMoved, err}
	}
	return nil, &projectHold{measureWhy(err), err}
}

// madeIn is nil when the folder with this name is the box that NightAgent made.
func madeIn(root *os.Root, name string, made *projectBox) error {
	box, err := openBox(root, name)
	if err != nil {
		return err
	}
	defer func() { _ = box.Close() }() // it was only read
	return made.in(box)
}

func makeTrashFolder(root *os.Root) error {
	err := checkTrashFolder(root)
	if errors.Is(err, fs.ErrNotExist) {
		if err = root.Mkdir(trashFolder, 0750); err == nil {
			err = sharedSync(syncIn(root, "."))
		}
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errNoTrash, err)
	}
	return nil
}

// checkTrashFolder is nil when the trash is a real folder, not a link.
func checkTrashFolder(root *os.Root) error {
	info, err := root.Lstat(trashFolder)
	if err == nil && !info.IsDir() {
		err = errTrashOther
	}
	return err
}

// beginTrash asks for the last time what holds the project, and saves that its folder
// goes, in one hold of e.mu. From then on nobody new can use the project.
func (e *engine) beginTrash(p project, wish trashWish, clock func() time.Time) (begun project, holds []projectHold, err error) {
	random := make([]byte, 8)
	if _, err = rand.Read(random); err != nil {
		return p, nil, err
	}
	trash := &projectTrash{
		Name: p.ID + "-" + hex.EncodeToString(random), Why: wish.why, Print: wish.check.print,
		Bytes: wish.check.size.bytes, Files: wish.check.size.files, At: roundedUp(clock()),
	}
	e.projectSaves.Lock()
	defer e.projectSaves.Unlock()
	schedules := e.holdSchedules()
	defer schedules.release()
	found := e.readProjectTexts()
	projectTextsRead()
	begun, err = e.saveEntry("trash", p, func(now project, s *settings) (project, error) {
		if !sameBox(now, p) {
			return now, errProjectChanged
		}
		if holds = append(now.heldByEntry(wish.why == trashUser), e.heldNow(p.ID, found, schedules)...); len(holds) > 0 {
			return now, errNotSaved
		}
		if err := wish.still(now, s); err != nil {
			return now, err
		}
		now.State, now.Trash = projectTrashing, trash
		return now, nil
	})
	if len(holds) > 0 {
		return p, newProjectCheck(holds, boxWalk{}).holds, nil
	}
	return begun, nil, err
}

// saveEntry changes the entry of a project and saves the list, in one hold of e.mu, so
// that what change asks there is still true at the save. A failed write stops all
// changes of projects, as any other one does. The caller holds projectSaves.
func (e *engine) saveEntry(action string, p project, change func(now project, s *settings) (project, error)) (project, error) {
	saved, s, broken, err := e.writeEntry(p, change)
	if broken != nil {
		e.failProjects(s, broken, action) // it takes e.mu, which is free again
		return p, broken
	}
	return saved, err
}

func (e *engine) writeEntry(p project, change func(now project, s *settings) (project, error)) (saved project, s *settings, broken, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s = e.s
	if e.projectsFault != nil {
		return p, s, nil, e.projectsFault
	}
	i := slices.IndexFunc(e.projects.Projects, func(q project) bool { return q.ID == p.ID })
	if i < 0 {
		return p, s, nil, errProjectChanged
	}
	if saved, err = change(e.projects.Projects[i], s); err != nil {
		return p, s, nil, err
	}
	next := projectsDisk{Version: projectsVersion, RootID: e.projects.RootID, Projects: slices.Clone(e.projects.Projects)}
	next.Projects[i] = saved
	if broken = writeProjects(s, next); broken == nil {
		e.projects = next
	}
	return saved, s, broken, nil
}

// moveBox renames a folder in the projects folder, never onto something, and not after
// a stop or a time-out.
func (e *engine) moveBox(root *os.Root, p project, from, to string) error {
	stop := e.stop
	return e.inMeasureTime(p.Path, func(ctx context.Context) error {
		if err := checkTrashFolder(root); err != nil { // it can be a link by now, and one of the names is in it
			return err
		}
		taken, err := hasName(root, to)
		if err != nil {
			return err
		}
		if taken {
			return errNameTaken
		}
		select {
		case <-stop: // ctx hears of it a moment later
			return context.Canceled
		default:
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = root.Rename(from, to); err == nil {
			return nil
		}
		// A share can say that a rename failed which worked, so both names must be there.
		stays, _ := hasName(root, from)
		if taken, _ = hasName(root, to); stays && taken {
			return errNameTaken
		}
		return err
	})
}

// hasName says whether anything has this name, also a link or a file.
func hasName(root *os.Root, name string) (bool, error) {
	_, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// boxInTrash says whether something has the name of this project in the trash.
func (e *engine) boxInTrash(root *os.Root, p project) (bool, error) {
	name, err := p.trashName()
	if err != nil {
		return false, err
	}
	var there bool
	err = e.inMeasureTime(p.Path, func(context.Context) error {
		err := checkTrashFolder(root)
		if err == nil {
			there, err = hasName(root, name)
		}
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	})
	if err != nil {
		return false, err // there belongs to the look, which can still run
	}
	return there, nil
}

// endTrash ends a move that began, also one that a stop cut short: it looks where the
// box is. failed is why the rename did not work, when that is known. The caller holds
// projectMoves.
func (e *engine) endTrash(root *os.Root, p project, clock func() time.Time, failed error) (project, []projectHold, error) {
	there, err := e.boxInTrash(root, p)
	if err != nil {
		return p, nil, &moveError{"look", err}
	}
	if !there {
		if failed == nil {
			if failed, err = e.lostBox(root, p); err != nil {
				return p, nil, err
			}
		}
		active, err := e.saveMoved(root, p, "trash", false, staysActive)
		if err != nil || failed == nil {
			return active, nil, err
		}
		return active, []projectHold{{heldNotMoved, failed}}, nil
	}
	walk, cause, err := e.lookAtMoved(root, p, clock)
	if err != nil {
		return p, nil, err
	}
	trashStep("looked")
	if cause != nil {
		return e.trashBack(root, p, walk, clock, cause)
	}
	trashed, err := e.saveMoved(root, p, "trash", true, staysTrashed(walk, clock, false))
	if err != nil {
		return p, nil, err
	}
	e.emitProjectTrashed(trashed)
	trashStep("trashed")
	return trashed, nil, nil
}

// lostBox is nil when the box is at its old place. Else it says where it was to be, because
// the entry forgets that name. An error says that the look did not end.
func (e *engine) lostBox(root *os.Root, p project) (lost, err error) {
	err = e.inMeasureTime(p.Path, func(context.Context) error { return madeIn(root, p.ID, p.Box) })
	switch {
	case err == nil:
		return nil, nil
	case errors.Is(err, errBoxMissing), errors.Is(err, errBoxOther):
		return fmt.Errorf("%w, and it is not at %s either", err, p.trashPath()), nil
	}
	return nil, &moveError{"look", err}
}

// lookAtMoved checks the box again at its new name, which no program knows. cause is
// why it must go back. An error says that the look did not end.
func (e *engine) lookAtMoved(root *os.Root, p project, clock func() time.Time) (walk boxWalk, cause, err error) {
	name := filepath.Join(trashFolder, p.Trash.Name)
	holds := heldByMounts(filepath.Join(root.Name(), name))
	walk = e.walkInTime(p, func(ctx context.Context) boxWalk { return walkBox(ctx, root, name, p.Box, clock) })
	if errors.Is(walk.err, context.DeadlineExceeded) || errors.Is(walk.err, context.Canceled) {
		return walk, nil, &moveError{"look", walk.err}
	}
	holds = append(holds, walk.holds()...)
	switch {
	case len(holds) > 0 && holds[0].cause != nil:
		cause = holds[0].cause
	case len(holds) > 0:
		cause = fmt.Errorf("the look after the move found a reason to stay: %s", holds[0].word)
	case p.Trash.Print == "" || walk.print != p.Trash.Print:
		cause = errPrintOther
	}
	return walk, cause, nil
}

// trashBack gives the box its old name again, whatever it is by now. When something
// else has that name, the box stays in the trash for a decision of the user.
func (e *engine) trashBack(root *os.Root, p project, walk boxWalk, clock func() time.Time, cause error) (project, []projectHold, error) {
	if allowed, _ := e.sweepAllowed(); !allowed {
		return p, nil, &moveError{"back", errMayNotMove}
	}
	err := e.moveBox(root, p, filepath.Join(trashFolder, p.Trash.Name), p.ID)
	if errors.Is(err, errNameTaken) {
		kept, err := e.saveMoved(root, p, "trash", true, staysTrashed(walk, clock, true))
		if err != nil {
			return p, nil, err
		}
		return kept, []projectHold{{heldNameTaken, cause}}, nil
	}
	if err != nil {
		return p, nil, &moveError{"back", err}
	}
	trashStep("back")
	active, err := e.saveMoved(root, p, "trash", false, staysActive)
	if err != nil {
		return p, nil, err
	}
	return active, []projectHold{{heldChanged, cause}}, nil
}

func staysActive(p *project) { p.State, p.Trash = projectActive, nil }

// staysTrashed is the change of an entry whose folder is in the trash. With decision
// it waits for the user.
func staysTrashed(walk boxWalk, clock func() time.Time, decision bool) func(*project) {
	return func(p *project) {
		trash := *p.Trash
		trash.At, trash.Stays = roundedUp(clock()), decision
		if walk.err == nil {
			trash.Bytes, trash.Files = walk.size.bytes, walk.size.files
		}
		p.State, p.Trash = projectStateTrashed, &trash
		if p.Clock != nil { // what held it before does not hold it any more
			p.Clock = p.Clock.heldBy(nil)
		}
	}
}

// saveMoved saves where the folder of a project is, when both folders are on the disk:
// after a power loss the file must not say more than the disk. An error is a
// moveError. inTrash says that the box is in the trash now. The caller holds
// projectMoves.
func (e *engine) saveMoved(root *os.Root, p project, action string, inTrash bool, change func(*project)) (project, error) {
	err := e.inMeasureTime(p.Path, func(context.Context) error {
		err := sharedSync(syncIn(root, trashFolder))
		if errors.Is(err, fs.ErrNotExist) && !inTrash { // nothing of ours was in it
			err = nil
		}
		return errors.Join(err, sharedSync(syncIn(root, ".")))
	})
	if err != nil {
		return p, &moveError{"sync", err}
	}
	e.projectSaves.Lock()
	defer e.projectSaves.Unlock()
	saved, err := e.saveEntry(action, p, func(now project, _ *settings) (project, error) {
		switch {
		case !e.projectsMayMove():
			return now, errMayNotMove
		case now.State != p.State || now.Trash == nil || now.Trash.Name != p.Trash.Name || now.Trash.Restoring != p.Trash.Restoring:
			return now, errProjectChanged
		}
		change(&now)
		return now, nil
	})
	if err != nil {
		return p, &moveError{"save", err}
	}
	return saved, nil
}

// endMoves ends each move and restore that a stop or an error cut short. Only a sweep
// does it, because before the schedules have loaded nothing may move.
func (e *engine) endMoves(clock func() time.Time) {
	disk, err := e.projectsNow()
	if err != nil {
		return // the log has it, and nothing changes until a restart
	}
	for _, p := range disk.Projects {
		if allowed, _ := e.sweepAllowed(); !allowed {
			return
		}
		if p.moving() {
			e.endMove(p.ID, clock)
		}
	}
}

func (e *engine) endMove(id string, clock func() time.Time) {
	e.projectMoves.Lock()
	defer e.projectMoves.Unlock()
	disk, err := e.projectsNow()
	i := slices.IndexFunc(disk.Projects, func(p project) bool { return p.ID == id && p.moving() })
	if err != nil || i < 0 { // another one has ended it meanwhile
		return
	}
	p := disk.Projects[i]
	root, err := e.projectRoot(p)
	if err != nil {
		emitProjectDeleteFailed(p, &moveError{"root", err}, true)
		return
	}
	defer func() { _ = root.Close() }()
	if p.State == projectTrashing {
		_, holds, err := e.endTrash(root, p, clock, nil)
		e.afterMove(p, p.Trash.Why, holds, err)
		return
	}
	if _, err = e.endRestore(root, p, nil); errors.Is(err, errMovePending) {
		emitProjectDeleteFailed(p, err, true)
	}
}

// trashSwept moves a project whose time is over, and that nothing held at the check of
// the sweep.
func (e *engine) trashSwept(p project, check projectCheck, clock func() time.Time) {
	_, holds, err := e.trashProject(p, trashWish{why: trashExpired, check: check, still: func(now project, s *settings) error {
		if !now.isTemporary() || !now.ended(clock(), warnDaysOf(s)) {
			return errNotSaved
		}
		return nil
	}}, clock)
	e.afterMove(p, trashExpired, holds, err)
}

// afterMove stores and tells how a move of a sweep ended, when the folder did not go.
// p is the entry before that.
func (e *engine) afterMove(p project, why string, holds []projectHold, err error) {
	if errors.Is(err, errMovePending) {
		emitProjectDeleteFailed(p, err, true)
	}
	if len(holds) == 0 {
		return
	}
	told, news := p, holds
	if why == trashExpired { // a wish of the user is not asked again each hour
		if told, news, err = e.storeHeld(p, holds); err != nil {
			return // project.save_failed says it
		}
	}
	for _, hold := range news {
		emitProjectHeld(told, hold)
		if hold.word == heldNotMoved {
			emitProjectDeleteFailed(p, hold.cause, why == trashExpired)
		}
	}
}

// storeHeld saves what held the project at the move, and returns what is new of that. A
// gate that closed meanwhile says nothing about the project.
func (e *engine) storeHeld(p project, holds []projectHold) (held project, news []projectHold, err error) {
	check := newProjectCheck(holds, boxWalk{})
	_, err = e.changeProjects("sweep", func(disk projectsDisk) (projectsDisk, error) {
		i := slices.IndexFunc(disk.Projects, func(q project) bool {
			return sameBox(q, p) && q.Clock != nil && (q.State == projectActive || q.Trash != nil && q.Trash.Stays)
		})
		if allowed, _ := e.sweepAllowed(); !allowed || i < 0 {
			return disk, errNotSaved
		}
		held = disk.Projects[i]
		news = check.notIn(held.Clock.Held)
		if slices.Equal(held.Clock.Held, check.words()) {
			return disk, errNotSaved
		}
		held.Clock = held.Clock.heldBy(check.words())
		disk.Projects[i] = held // projectsNow gave a copy of the list
		return disk, nil
	})
	return held, news, err
}

func (e *engine) emitProjectTrashed(p project) {
	days := e.trashDays()
	events.emit(projectTrashed, where{}, "The folder of the project "+p.Name+" was moved to the trash. It can be restored until its days there are over, and then NightAgent deletes it for good",
		fields{"project": p.ID, "bytes": p.Trash.Bytes, "files": p.Trash.Files, "why": p.Trash.Why, "delete_at": p.deleteAt(days)})
}

// emitProjectDeleteFailed logs a move to or from the trash that failed or has not ended.
// again says that NightAgent tries by itself: a wish of the user that failed is given up.
func emitProjectDeleteFailed(p project, err error, again bool) {
	stage, then := "move", "It stays where it is. Correct the cause, then try again"
	if again {
		then = "NightAgent looks at it again within the hour"
	}
	var at *moveError
	if errors.As(err, &at) {
		stage = at.stage
	}
	events.emit(projectDeleteFailed, where{}, "The folder of the project "+p.Name+" could not be moved to or from the trash. "+then,
		fields{"project": p.ID, "path": filepath.Dir(p.Path), "stage": stage, "err": err})
}
