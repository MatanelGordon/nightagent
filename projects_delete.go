package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	syncatomic "sync/atomic"
	"syscall"
	"time"
)

// The deletion of a project folder for good, after its days in the trash. A sweep looks
// at the folder again, saves the state deleting, removes the files and saves that the
// project is removed. Every doubt leads to a folder that stays in the trash. After
// deleting is saved there is no way back: each later sweep goes on with what is left,
// also after a crash, as long as the folder is the box that NightAgent made.

const (
	deletedGraceOver = "grace_over" // the days in the trash were over
	deleteRounds     = 20           // the most rounds of a deletion in one sweep
)

var (
	errDeleteMounted = errors.New("another disk or folder is mounted in the folder of the project")
	errDeleteNew     = errors.New("a file is newer than the last look before the deletion, so something still writes in the folder")
	errDeleteSwapped = errors.New("something else got the name of this folder during the deletion")
	errDeleteState   = errors.New("the list of projects does not say that the deletion of this folder may go on")
)

// deleteNamed is a test hook: a deletion is about to look at this name in the box, and
// at the end at the box itself, which is ".".
var deleteNamed = func(name string) error { return nil }

// counted is what is known of a folder in the trash after a sweep at now. Only the time
// in which NightAgent looked counts. So a service that was off, a clock that jumps and a
// shorter projects.trash_days never lead to a deletion that nobody could see coming.
func (t projectTrash) counted(now time.Time, days int) projectTrash {
	now = now.UTC()
	whole := roundedUp(now.AddDate(0, 0, days))
	if t.Seen.IsZero() { // no sweep has seen it yet, or the release before moved it
		t.Seen, t.Due, t.Days = t.At, roundedUp(t.At.AddDate(0, 0, days)), days
	}
	if !t.countFits(now) {
		t.At, t.Seen, t.Due, t.Days = roundedUp(now), now, whole, days
	}
	if now.Sub(t.Seen) > clockPause { // never a part of a sum: a long time does not fit in it
		left := min(max(t.Due.Sub(t.Seen), 0), time.Duration(t.Days)*clockDay)
		t.Due = roundedUp(now.Add(left))
	}
	switch {
	case days > t.Days:
		t.Due = roundedUp(t.Due.AddDate(0, 0, days-t.Days))
	case days < t.Days && whole.Before(t.Due):
		t.Due = whole
	}
	t.Seen, t.Days = now.Truncate(time.Second), days
	return t
}

// countFits says whether sweeps can have written these times, and whether the clock is
// still where it was. A sweep after the clock went back by up to an hour can save an end
// that is earlier by that, and the minute is for the rounding.
func (t projectTrash) countFits(now time.Time) bool {
	return !t.At.IsZero() && !t.Seen.After(now.Add(time.Hour)) && t.Days >= 1 && t.Days <= 90 &&
		!t.Due.Before(t.At.AddDate(0, 0, t.Days).Add(-time.Hour-time.Minute))
}

// over says that the days in the trash are over. It is right only after counted.
func (t projectTrash) over(now time.Time) bool { return !t.Due.IsZero() && !now.Before(t.Due) }

// waitsInTrash says that the days of the folder in the trash count. One that waits for
// a decision of the user, or that comes back, is never deleted by itself.
func (p project) waitsInTrash() bool {
	return p.State == projectStateTrashed && p.Trash != nil && !p.Trash.Restoring && !p.Trash.Stays
}

// sweepTrash counts the days of all folders in the trash in one save, and then deletes
// those whose days are over. Nothing else deletes a folder.
func (e *engine) sweepTrash(clock func() time.Time) {
	swept := false
	disk, err := e.changeProjects("sweep", func(disk projectsDisk) (projectsDisk, error) {
		if allowed, _ := e.sweepAllowed(); !allowed {
			return disk, errNotSaved
		}
		swept = true
		now, days, counts := clock(), e.trashDays(), false
		for i, p := range disk.Projects {
			if !p.waitsInTrash() {
				continue
			}
			trash := p.Trash.counted(now, days)
			if !trash.over(now) { // a later end tells it again
				trash.Held = nil
			}
			disk.Projects[i].Trash, counts = &trash, true // projectsNow gave a copy of the list
		}
		if !counts {
			return disk, errNotSaved
		}
		return disk, nil
	})
	if err != nil || !swept { // project.save_failed says the first
		return
	}
	for _, p := range disk.Projects {
		if allowed, _ := e.sweepAllowed(); !allowed {
			return
		}
		switch {
		case p.waitsInTrash() && p.Trash.over(clock()):
			e.deleteTrashed(p, clock)
		case p.State == projectDeleting && p.Trash != nil:
			e.endDelete(p, clock)
		}
	}
}

func (e *engine) trashDays() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return trashDaysOf(e.s)
}

// deleteTrashed looks at a folder whose days in the trash are over, without a lock, and
// deletes it when nothing holds it.
func (e *engine) deleteTrashed(p project, clock func() time.Time) {
	looked := clock()
	holds := e.heldInTrash(p, clock)
	trashStep("due")
	if e.deletionBegins(p, holds, looked, clock) {
		e.endDelete(p, clock)
	}
}

// deletionBegins saves that the folder is deleted, or what holds it. It does not wait
// for a move: the look would be old by then, and a Restore of the user goes first. The
// next sweep looks again.
func (e *engine) deletionBegins(p project, holds []projectHold, looked time.Time, clock func() time.Time) bool {
	if !e.projectMoves.TryLock() {
		return false
	}
	defer e.projectMoves.Unlock()
	if len(holds) == 0 {
		var err error
		if holds, err = e.beginDelete(p, looked, clock); err != nil {
			return false
		}
	}
	if len(holds) > 0 {
		e.tellInTrash(p, holds)
		return false
	}
	trashStep("deleting")
	return true
}

// heldInTrash returns every reason why a folder in the trash must not be deleted. The
// caller holds no lock. What uses the project is looked at last, because that changes
// fastest.
func (e *engine) heldInTrash(p project, clock func() time.Time) []projectHold {
	holds := p.heldByTrashEntry()
	if name, err := p.trashName(); err != nil {
		holds = append(holds, projectHold{heldReplaced, err})
	} else {
		holds = append(holds, e.heldByTrashBox(p, name, clock)...)
	}
	return newProjectCheck(append(holds, e.heldByUse(p.ID)...), boxWalk{}).holds
}

// heldByTrashEntry is heldByEntry for a project that is in the trash.
func (p project) heldByTrashEntry() []projectHold {
	return slices.DeleteFunc(p.heldByEntry(p.Trash.Why == trashUser), func(h projectHold) bool { return h.word == heldNotActive })
}

// heldByTrashBox looks at the box in the trash. Its files must be as they were at the
// move: one that changed there is for the user to decide.
func (e *engine) heldByTrashBox(p project, name string, clock func() time.Time) []projectHold {
	root, err := e.projectRoot(p)
	if err != nil {
		return []projectHold{rootHold(err)}
	}
	defer func() { _ = root.Close() }() // it was only read
	if err = e.inMeasureTime(p.Path, func(context.Context) error { return checkTrashFolder(root) }); err != nil {
		return []projectHold{{trashWhy(err), err}}
	}
	holds := heldByMounts(filepath.Join(root.Name(), name))
	walk := e.walkInTime(p, func(ctx context.Context) boxWalk { return walkBox(ctx, root, name, p.Box, clock) })
	if walk.err == nil && (p.Trash.Print == "" || walk.print != p.Trash.Print) {
		holds = append(holds, projectHold{word: heldTouched})
	}
	return append(holds, walk.holds()...)
}

// trashWhy is the word for an error of a look at the trash.
func trashWhy(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return heldUnknown
	case errors.Is(err, errTrashOther):
		return heldReplaced
	}
	return measureWhy(err)
}

// beginDelete asks for the last time what holds the project, and saves that its folder
// is deleted, in one hold of e.mu. looked is when the slow look began: a file that is
// newer was not in it. The caller holds projectMoves.
func (e *engine) beginDelete(p project, looked time.Time, clock func() time.Time) (holds []projectHold, err error) {
	e.projectSaves.Lock()
	defer e.projectSaves.Unlock()
	schedules := e.holdSchedules()
	defer schedules.release()
	found := e.readProjectTexts()
	projectTextsRead()
	_, err = e.saveEntry("delete", p, func(now project, s *settings) (project, error) {
		if !sameBox(now, p) || !now.waitsInTrash() || now.Trash.Name != p.Trash.Name || now.Trash.Print != p.Trash.Print {
			return now, errProjectChanged
		}
		if at := clock(); !now.Trash.counted(at, trashDaysOf(s)).over(at) {
			return now, errNotSaved
		}
		if holds = append(now.heldByTrashEntry(), e.heldNow(p.ID, found, schedules)...); len(holds) > 0 {
			return now, errNotSaved
		}
		trash := *now.Trash
		trash.Deleting, trash.Held = looked.UTC().Truncate(time.Second), nil
		now.State, now.Trash = projectDeleting, &trash
		return now, nil
	})
	if len(holds) > 0 {
		return newProjectCheck(holds, boxWalk{}).holds, nil
	}
	return nil, err
}

// endDelete removes what is left of a folder whose deletion began, also of one that a
// stop cut short. It works in rounds, so that a Restore of another project waits for one
// round at most.
func (e *engine) endDelete(p project, clock func() time.Time) {
	for round := 1; e.deleteRound(p, clock, round == deleteRounds); round++ {
	}
}

// deleteRound says whether another round is to follow: this one came to the end of its
// time and removed something.
func (e *engine) deleteRound(p project, clock func() time.Time, last bool) (again bool) {
	e.projectMoves.Lock()
	defer e.projectMoves.Unlock()
	p, still := e.stillDeleting(p)
	if allowed, _ := e.sweepAllowed(); !still || !allowed {
		return false
	}
	removed, holds := e.deleteOnce(p, clock)
	if len(holds) == 1 && errors.Is(holds[0].cause, context.DeadlineExceeded) && removed > 0 && !last {
		return true
	}
	if len(holds) > 0 {
		e.tellInTrash(p, holds)
	}
	return false
}

// stillDeleting is the entry of a project as it is now, when its deletion goes on.
func (e *engine) stillDeleting(p project) (project, bool) {
	disk, err := e.projectsNow()
	i := slices.IndexFunc(disk.Projects, func(q project) bool {
		return q.ID == p.ID && q.State == projectDeleting && q.Trash != nil && q.Trash.Name == p.Trash.Name
	})
	if err != nil || i < 0 {
		return p, false
	}
	return disk.Projects[i], true
}

// mayNotDelete are the reasons in the entry why its deletion must not go on. The file
// can be edited by hand.
func (p project) mayNotDelete() []projectHold {
	_, err := p.trashName()
	if err == nil && (p.Trash.Stays || p.Trash.Restoring || p.Trash.Deleting.IsZero()) {
		err = errDeleteState
	}
	if err != nil {
		return []projectHold{{heldReplaced, &moveError{"look", err}}}
	}
	return p.heldByTrashEntry()
}

// deleteOnce is one round. It returns how many names it removed, and why the deletion
// has not ended. The caller holds projectMoves.
func (e *engine) deleteOnce(p project, clock func() time.Time) (removed int64, holds []projectHold) {
	if holds = p.mayNotDelete(); len(holds) > 0 {
		return 0, holds
	}
	root, err := e.projectRoot(p)
	if err != nil {
		hold := rootHold(err)
		return 0, []projectHold{{hold.word, &moveError{"root", err}}}
	}
	defer func() { _ = root.Close() }()
	if holds = heldByMounts(p.trashPath()); len(holds) > 0 {
		return 0, holds
	}
	there, err := e.boxInTrash(root, p)
	if err != nil {
		return 0, []projectHold{{trashWhy(err), &moveError{"look", err}}}
	}
	if there {
		if removed, err = e.deleteBox(root, p, clock); err != nil {
			return removed, []projectHold{{deleteWhy(err), &moveError{"delete", err}}}
		}
	}
	trashStep("gone")
	if err = e.finishDelete(root, p, clock); err != nil {
		return removed, []projectHold{{deleteWhy(err), err}}
	}
	return removed, nil
}

// deleteWhy is the word for why a deletion stopped.
func deleteWhy(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded): // also errFolderStuck
		return heldSlow
	case errors.Is(err, errBoxOther), errors.Is(err, errBoxMissing), errors.Is(err, errTrashOther):
		return heldReplaced
	case errors.Is(err, errDeleteMounted):
		return heldMounted
	}
	return heldNotDeleted
}

// deleteBox removes the box in the time of a measurement. It stops by itself a little
// earlier: an operation that is overdue would keep the next round from its turn.
func (e *engine) deleteBox(root *os.Root, p project, clock func() time.Time) (removed int64, err error) {
	name, err := p.trashName()
	if err != nil {
		return 0, err
	}
	end, until := time.Now().Add(projectMeasureTime*3/4), clock().Add(time.Minute)
	count := &syncatomic.Int64{} // the work can go on after an error
	err = e.inMeasureTime(p.Path, func(ctx context.Context) error {
		ctx, cancel := context.WithDeadline(ctx, end)
		defer cancel()
		d := &boxDeleter{ctx: ctx, since: p.Trash.Deleting, until: until, removed: count}
		return d.run(root, name, p.Box)
	})
	return count.Load(), err
}

// finishDelete saves that the project is removed, with a small record, when the folder is
// gone and the disk has confirmed it. The caller holds projectMoves.
func (e *engine) finishDelete(root *os.Root, p project, clock func() time.Time) error {
	gone, err := e.saveMoved(root, p, "delete", false, func(p *project) {
		p.Deleted = &projectDeleted{
			At: roundedUp(clock()), Bytes: p.Trash.Bytes, Files: p.Trash.Files, Why: deletedGraceOver, LastActivity: p.lastActivity(),
		}
		p.State, p.Trash, p.Clock = projectStateRemoved, nil, nil
	})
	if err != nil {
		return err
	}
	events.emit(projectFilesDeleted, where{}, "The folder of the project "+gone.Name+" was deleted for good. Its history, answers and reports stay", fields{
		"project": gone.ID, "name": gone.Name, "bytes": gone.Deleted.Bytes, "files": gone.Deleted.Files,
		"why": gone.Deleted.Why, "last_activity": gone.Deleted.LastActivity,
	})
	trashStep("deleted")
	return nil
}

// boxDeleter removes one box, and it is the only code that removes the files of a
// project. Every removal goes through box, which is open on the box itself, one name at
// a time. So no link and no folder that was replaced can lead out of the box: a link is
// removed and not followed, and a program that puts a link in the place of a folder in
// the middle of the work changes only which names in the box go first.
type boxDeleter struct {
	ctx    context.Context
	box    *os.Root
	device uint64 // of the box itself
	// A file with a time after since and not after until came after the last look.
	since, until time.Time
	removed      *syncatomic.Int64
	failed       error // the first name that could not be removed
}

// run removes the box with this name in root. The token and the folder work go last, so
// that the next try knows the box again.
func (d *boxDeleter) run(root *os.Root, name string, made *projectBox) error {
	if err := checkTrashFolder(root); err != nil { // it can be a link by now
		return err
	}
	box, err := openBox(root, name)
	if errors.Is(err, errBoxMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = box.Close() }() // only its names were used
	d.box = box
	if err = d.isOurs(made); err != nil {
		return err
	}
	if err = errors.Join(d.emptyBox(made), d.failed); err != nil {
		return err
	}
	return d.removeBox(root, name)
}

// isOurs is nil when the box is the one that NightAgent made, or the last of it: an
// earlier try can have removed the folder work and then the token.
func (d *boxDeleter) isOurs(made *projectBox) error {
	err := made.in(d.box)
	if !errors.Is(err, errBoxOther) || made == nil || made.Inode == 0 {
		return err
	}
	var rest []string
	switch token, err := readBoxToken(d.box); {
	case err == nil && token == made.Token:
		rest = []string{boxToken}
	case !errors.Is(err, errMarkMissing):
		return errors.Join(errBoxOther, err)
	}
	only, err := d.hasOnly(rest...)
	if err == nil && !only {
		err = errBoxOther
	}
	return err
}

// hasOnly says whether nothing but these names is in the box.
func (d *boxDeleter) hasOnly(names ...string) (bool, error) {
	folder, err := d.box.Open(".")
	if err != nil {
		return false, err
	}
	defer func() { _ = folder.Close() }() // it was only read
	found, err := folder.Readdirnames(len(names) + 1)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return err == nil && !slices.ContainsFunc(found, func(name string) bool { return !slices.Contains(names, name) }), err
}

// emptyBox removes all but the token and the folder work, and then all in that folder.
func (d *boxDeleter) emptyBox(made *projectBox) error {
	info, err := d.box.Lstat(".")
	if err != nil {
		return err
	}
	d.device = walkDevice(".", info)
	if err = d.empty(".", info); err != nil {
		return err
	}
	info, err = d.box.Lstat(boxWork)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return err
	case !info.IsDir() || inodeOf(info) != made.Inode:
		return errBoxOther
	}
	return d.empty(boxWork, info)
}

// removeBox removes the folder work, the token and the box. Something that came
// meanwhile stops it, because only an empty folder can be removed.
func (d *boxDeleter) removeBox(root *os.Root, name string) error {
	err := d.mayRemove(boxWork)
	if err == nil {
		err = d.drop(d.box, boxWork)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	only, err := d.hasOnly(boxToken)
	if err == nil && !only {
		err = fmt.Errorf("%w: it is directly in the box", errDeleteNew)
	}
	if err == nil {
		err = d.mayRemove(boxToken)
	}
	if err == nil {
		err = d.drop(d.box, boxToken)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err = d.mayRemove("."); err == nil {
		err = stillAt(root, name, d.box)
	}
	if err != nil {
		return err
	}
	return d.drop(root, name)
}

func (d *boxDeleter) mayRemove(name string) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	return deleteNamed(name)
}

// drop removes one name, which is a link, a file or an empty folder.
func (d *boxDeleter) drop(in *os.Root, name string) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	err := in.Remove(name)
	if err == nil {
		d.removed.Add(1)
	}
	return err
}

// remove removes a name in the box and all below it. A failure of one name does not stop
// the others: the first one is noted. An error stops all.
func (d *boxDeleter) remove(name string) (gone bool, err error) {
	if err = d.mayRemove(name); err == nil {
		gone, err = d.removeAt(name)
	}
	switch {
	case err == nil:
		return gone, nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, errDeleteMounted), errors.Is(err, errDeleteNew):
		return false, err
	case d.failed == nil:
		d.failed = err
	}
	return false, nil
}

func (d *boxDeleter) removeAt(name string) (gone bool, err error) {
	if len(name) > walkPath {
		return false, syscall.ENAMETOOLONG
	}
	info, err := d.box.Lstat(name)
	switch {
	case err != nil:
	case info.IsDir():
		err = d.empty(name, info)
	case info.Mode().IsRegular() && info.ModTime().After(d.since) && !info.ModTime().After(d.until):
		err = fmt.Errorf("%w: %s", errDeleteNew, name)
	}
	if err == nil {
		err = d.drop(d.box, name)
	}
	if errors.Is(err, fs.ErrNotExist) { // somebody else took it away
		return false, nil
	}
	return err == nil, err
}

// empty removes all in a folder of the box. Names that go while the folder is read can
// hide others, so it reads again until nothing more goes.
func (d *boxDeleter) empty(name string, info fs.FileInfo) error {
	if walkDevice(name, info) != d.device {
		return fmt.Errorf("%w: %s", errDeleteMounted, name)
	}
	folder, err := d.open(name, info)
	if err != nil {
		return err
	}
	defer func() { _ = folder.Close() }() // it was only read
	for {
		gone, err := d.pass(folder, name)
		if err != nil || !gone {
			return err
		}
		if _, err = folder.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
}

// open opens the folder that info is of. One that its owner may not change, as in a
// cache of Go modules, gets that permission first. When that does not work the removal
// says it.
func (d *boxDeleter) open(name string, info fs.FileInfo) (*os.File, error) {
	folder, err := d.box.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0) // it can be a pipe by now
	if err != nil {
		return nil, err
	}
	opened, err := folder.Stat()
	if err == nil && !os.SameFile(opened, info) {
		err = fmt.Errorf("%w: %s", errDeleteSwapped, name)
	}
	if err != nil {
		_ = folder.Close()
		return nil, err
	}
	if info.Mode()&0700 != 0700 {
		_ = folder.Chmod(info.Mode() | 0700)
	}
	return folder, nil
}

// pass reads a folder once, a part of the names at a time, and says whether it removed
// any of them. The token and the folder work of the box stay.
func (d *boxDeleter) pass(folder *os.File, name string) (gone bool, err error) {
	for {
		names, err := folder.Readdirnames(walkNames)
		if errors.Is(err, io.EOF) {
			return gone, nil
		}
		if err != nil {
			return gone, err
		}
		for _, next := range names {
			if name == "." && (next == boxToken || next == boxWork) {
				continue
			}
			one, err := d.remove(filepath.Join(name, next))
			if err != nil {
				return gone, err
			}
			gone = gone || one
		}
	}
}

// tellInTrash saves and tells what holds a folder in the trash, or what stopped its
// deletion: each reason once, also over a restart. A stop, a gate that closed and an
// entry that changed say nothing about the folder.
func (e *engine) tellInTrash(p project, holds []projectHold) {
	if slices.ContainsFunc(holds, func(h projectHold) bool {
		return errors.Is(h.cause, context.Canceled) || errors.Is(h.cause, errMayNotMove) || errors.Is(h.cause, errProjectChanged)
	}) {
		return
	}
	news, err := e.storeInTrash(p, newProjectCheck(holds, boxWalk{}))
	if err != nil {
		return // project.save_failed says it
	}
	for _, hold := range news {
		if p.State == projectDeleting {
			emitProjectNotDeleted(p, hold)
		} else {
			emitProjectHeld(p, hold)
		}
	}
}

// storeInTrash saves the words and returns what is new of them.
func (e *engine) storeInTrash(p project, check projectCheck) (news []projectHold, err error) {
	_, err = e.changeProjects("sweep", func(disk projectsDisk) (projectsDisk, error) {
		i := slices.IndexFunc(disk.Projects, func(q project) bool {
			return q.ID == p.ID && q.Path == p.Path && q.State == p.State && q.Trash != nil && q.Trash.Name == p.Trash.Name
		})
		if allowed, _ := e.sweepAllowed(); !allowed || i < 0 {
			return disk, errNotSaved
		}
		trash := *disk.Projects[i].Trash
		if slices.Equal(trash.Held, check.words()) {
			return disk, errNotSaved
		}
		news, trash.Held = check.notIn(trash.Held), check.words()
		disk.Projects[i].Trash = &trash // projectsNow gave a copy of the list
		return disk, nil
	})
	return news, err
}

// emitProjectNotDeleted logs why a deletion that began has not ended.
func emitProjectNotDeleted(p project, hold projectHold) {
	stage, err := "look", hold.cause
	switch {
	case err != nil:
	case hold.word == heldMounted:
		err = errDeleteMounted
	default:
		err = errDeleteState
	}
	var at *moveError
	if errors.As(err, &at) {
		stage = at.stage
	}
	events.emit(projectDeleteFailed, where{}, "The folder of the project "+p.Name+" could not be deleted from the trash. A part of its files may be gone. NightAgent tries again within the hour",
		fields{"project": p.ID, "path": p.trashPath(), "stage": stage, "err": err})
}

// trashSentence is heldSentence for a folder in the trash, or for one whose deletion
// began.
func (p project) trashSentence(word string) string {
	place := p.trashPath()
	what, then := heldWords(word, place, filepath.Dir(filepath.Dir(p.Path)))
	more := " You can also restore the project to keep the files, or remove it from the list and delete the folder yourself."
	switch word {
	case heldNotDeleted:
		return "NightAgent could not delete everything in " + place + ". A part of the files may be gone. Activity has the error. Correct the cause, and NightAgent tries again each hour."
	case heldTouched:
		return "Something in the folder " + place + " changed while it was in the trash, so NightAgent does not delete it by itself. Restore the project to keep the files, or remove it from the list and delete the folder yourself."
	case heldNotManaged, heldNotTemporary, heldMachine:
		what, then = "the list of projects did not say that NightAgent made the folder "+place+" on this machine and may delete it", "Somebody can have changed the file projects.json."
	case heldMark:
		more = ""
	case heldReplaced:
		then, more = "Bring the right folder back.", " If you cannot, remove the project from the list. NightAgent leaves what is there as it is."
	case heldSlow:
		then = "Check that its disk answers."
	case heldGit:
		then = "NightAgent cannot check yet whether all work in it was pushed."
	case heldMounted:
		then = "Unmount it."
	}
	switch {
	case what == "":
		return ""
	case p.State == projectDeleting:
		if word == heldReplaced {
			then += " If you cannot, move away what is at " + place + "."
		}
		return "When NightAgent last looked, " + what + ", so it could not go on with the deletion of the folder. " + then + " A part of the files may be gone. NightAgent tries again each hour."
	}
	return "When NightAgent last looked, " + what + ", so the folder stays in the trash. " + then + more
}

// heldInTrashNow has a sentence for each word of the last look at the trash. A word that
// only a later release knows has none.
func (p project) heldInTrashNow() []string {
	var sentences []string
	for _, word := range p.Trash.Held {
		if sentence := p.heldSentence(word); sentence != "" {
			sentences = append(sentences, sentence)
		}
	}
	return sentences
}
