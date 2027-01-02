package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"time"
)

// What keeps the folder of a project where it is. projects_trash.go moves it when
// nothing does. Nothing here moves, changes or writes anything in the projects
// folder, and every doubt is a reason to stay.

// The words of the reasons. They are stored and written as project.held, so none may
// get another meaning.
const (
	heldNotManaged   = "not_managed"   // NightAgent did not make its folder
	heldNotTemporary = "not_temporary" // it does not end by itself, and nobody asked
	heldMachine      = "machine"       // its folder is on another machine
	heldNotActive    = "not_active"
	heldMark         = "mark" // the projects folder cannot be used
	// These three are the words of measureWhy.
	heldReplaced   = "replaced"
	heldUnreadable = "unreadable"
	heldSlow       = "time"

	heldMounted = "mounted" // another disk or folder is mounted in its box
	heldGit     = "git"     // there is a git repository, which nothing checks yet
	heldInUse   = "in_use"
	heldUnknown = "unknown" // what uses it cannot be known
	heldBusy    = "busy"    // a download, push or clone works on its folder

	// These three come from the move to the trash (projects_trash.go).
	heldChanged   = "changed"    // it was not the same after the move, so it went back
	heldNotMoved  = "not_moved"  // the rename, or the folder .trash, did not work
	heldNameTaken = "name_taken" // it could not go back, so it stays in the trash

	// These two come from the deletion (projects_delete.go).
	heldTouched    = "touched"     // something in it changed while it was in the trash
	heldNotDeleted = "not_deleted" // the deletion began, and something could not be removed
)

// heldOrder is the order of the words in a check.
var heldOrder = []string{
	heldNotManaged, heldNotTemporary, heldMachine, heldNotActive, heldMark, heldReplaced, heldUnreadable, heldSlow,
	heldMounted, heldGit, heldInUse, heldUnknown, heldBusy,
	heldChanged, heldNotMoved, heldNameTaken, heldTouched, heldNotDeleted,
}

var (
	errNotLooked    = errors.New("the folder of this project is not one that NightAgent looks at")
	errBoxElsewhere = errors.New("the folder of the project is not in the projects folder of the settings")
	errNoMounts     = errors.New("the list of mounted disks cannot be read")
	errMayNotMove   = errors.New("NightAgent is stopping, or it cannot be sure of its queue, schedules, projects or runs")
)

// projectHold is one reason why the folder of a project must stay.
type projectHold struct {
	word  string
	cause error // what could not be read or is not as it must be, for the log, or nil
}

// projectCheck is what one look found. Without holds nothing was in the way at that
// moment.
type projectCheck struct {
	holds []projectHold // each word once, in heldOrder
	size  projectSize
	print string // of the files, see projectWalk; empty after an error
	err   error  // why the walk gave no size
}

func newProjectCheck(holds []projectHold, walk boxWalk) projectCheck {
	check := projectCheck{size: walk.size, print: walk.print, err: walk.err}
	for _, word := range heldOrder {
		if i := slices.IndexFunc(holds, func(h projectHold) bool { return h.word == word }); i >= 0 {
			check.holds = append(check.holds, holds[i])
		}
	}
	for _, hold := range holds { // a word that heldOrder forgot must not free a folder
		if !slices.Contains(check.words(), hold.word) {
			check.holds = append(check.holds, hold)
		}
	}
	return check
}

// words are the words of the holds, or nil.
func (c projectCheck) words() []string {
	var words []string
	for _, hold := range c.holds {
		words = append(words, hold.word)
	}
	return words
}

// notIn are the holds whose words are not among these.
func (c projectCheck) notIn(words []string) []projectHold {
	return slices.DeleteFunc(slices.Clone(c.holds), func(h projectHold) bool { return slices.Contains(words, h.word) })
}

// projectHeld returns every reason why the folder of a project must stay, and what
// the walk of its box found. asked: the user wants it gone, so it need not be
// temporary. The answer is true only for the moment of the look: whoever moves the
// folder asks again under the locks. The caller holds no lock, because this reads
// disks, and it takes recurring.files and then e.mu by itself. What uses the project
// is looked at last, because that changes fastest.
func (e *engine) projectHeld(p project, asked bool, clock func() time.Time) projectCheck {
	holds, walk := p.heldByEntry(asked), boxWalk{err: errNotLooked}
	if p.Managed && p.Box != nil && p.Box.Token != "" && p.Machine == "" {
		var found []projectHold
		found, walk = e.heldByDisk(p, clock)
		holds = append(holds, found...)
	}
	return newProjectCheck(append(holds, e.heldByUse(p.ID)...), walk)
}

// heldByEntry are the reasons that the entry of the project gives by itself.
func (p project) heldByEntry(asked bool) []projectHold {
	var holds []projectHold
	for _, reason := range []struct {
		word  string
		holds bool
	}{
		{heldNotManaged, !p.Managed || p.Box == nil || p.Box.Token == ""},
		{heldNotTemporary, !asked && (p.Temporary == nil || checkTemporaryDays(p.Temporary) != nil)},
		{heldMachine, p.Machine != ""},
		{heldNotActive, p.State != projectActive},
	} {
		if reason.holds {
			holds = append(holds, projectHold{word: reason.word})
		}
	}
	return holds
}

// heldByDisk looks at the projects folder and at the box of the project, not longer
// than a measurement may take.
func (e *engine) heldByDisk(p project, clock func() time.Time) ([]projectHold, boxWalk) {
	disk, err := e.projectsNow()
	if err != nil {
		return []projectHold{{heldUnknown, err}}, boxWalk{err: err}
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	holds := heldByMounts(filepath.Dir(p.Path)) // also when the walk hangs, as in a share that is gone
	handed := make(chan *os.Root, 1)            // the open projects folder, which whoever takes it closes
	walkAll := func(ctx context.Context) boxWalk { return walkPlaced(ctx, p, clock) }
	switch root, err := e.markedRoot(s, disk); {
	case errors.Is(err, context.Canceled):
		holds = append(holds, projectHold{heldUnknown, err})
	case err != nil: // the box is walked where projects.json says it is, as a measurement does
		holds = append(holds, projectHold{heldMark, err})
	case p.Path != filepath.Join(root.Name(), p.ID, boxWork):
		_ = root.Close()
		holds = append(holds, projectHold{heldReplaced, errBoxElsewhere})
	default:
		handed <- root
		walkAll = func(ctx context.Context) boxWalk {
			select {
			case root := <-handed:
				defer func() { _ = root.Close() }() // it was only read
				return walkIn(ctx, root, p, clock)
			default:
				return boxWalk{err: errNotLooked}
			}
		}
	}
	walk := e.walkInTime(p, walkAll)
	select {
	case root := <-handed: // the walk did not begin in time
		_ = root.Close()
	default:
	}
	return append(holds, walk.holds()...), walk
}

// openMarkedRoot opens the projects folder. Tests replace it.
var openMarkedRoot = openManagedRoot

// markedRoot is the projects folder of the settings, when it has the mark of the list.
// The look has a key of its own: it waits for the folders of the sources too, and one of
// them that does not answer must not stop a measurement of a project.
func (e *engine) markedRoot(s *settings, disk projectsDisk) (*os.Root, error) {
	var root *os.Root
	err := e.inMeasureTime("the mark of the projects folder", func(ctx context.Context) error {
		opened, err := openMarkedRoot(s, disk)
		if err == nil && ctx.Err() != nil { // nobody waits for it any more
			_ = opened.Close()
			return ctx.Err()
		}
		root = opened
		return err
	})
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("the projects folder, or a folder that it must be separate from, such as that of a source, did not answer: %w", err)
	}
	if err != nil {
		return nil, err // root belongs to the look, which can still run
	}
	return root, nil
}

// heldByMounts looks for a mount at the box or below it. The walk does not see each
// one: a folder that is mounted from the same disk has the same device.
func heldByMounts(box string) []projectHold {
	mounts := mountPoints()
	switch {
	case len(mounts) == 0 && runtime.GOOS == "linux": // other systems have no such list
		return []projectHold{{heldUnreadable, errNoMounts}}
	case slices.ContainsFunc(mounts, func(m mountPoint) bool { return contains(box, m.Path) }):
		return []projectHold{{word: heldMounted}}
	}
	return nil
}

// holds are the reasons that a walk found. What it saw before an error counts.
func (w boxWalk) holds() []projectHold {
	var holds []projectHold
	switch {
	case errors.Is(w.err, context.Canceled): // the service stops, which says nothing about the folder
		holds = append(holds, projectHold{heldUnknown, w.err})
	case w.err != nil:
		holds = append(holds, projectHold{measureWhy(w.err), w.err})
	}
	if w.otherDisk {
		holds = append(holds, projectHold{word: heldMounted})
	}
	if w.repository {
		holds = append(holds, projectHold{word: heldGit})
	}
	return holds
}

// heldByUse looks at what uses the project, as surely as saveUnused does. The caller
// does not hold e.mu.
func (e *engine) heldByUse(id string) []projectHold {
	schedules := e.holdSchedules()
	defer schedules.release()
	found := e.readProjectTexts()
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.heldNow(id, found, schedules)
}

// projectUseNow is what uses a project by the files of this moment, for a refusal.
// The caller does not hold e.mu.
func (e *engine) projectUseNow(id string) *projectUse {
	schedules := e.holdSchedules()
	defer schedules.release()
	uses, found := &projectUses{byID: map[string]*projectUse{}}, e.readProjectTexts()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.addAllUsers(uses, found, schedules)
	return uses.of(id)
}

// heldNow are the reasons that can come at any moment: what uses the project, a
// gate that is closed, and work on its folder. The caller holds the files of the
// schedules and e.mu. Whoever moves the folder saves that in the same hold of e.mu.
func (e *engine) heldNow(id string, found map[string]foundText, schedules heldSchedules) []projectHold {
	uses := &projectUses{byID: map[string]*projectUse{}}
	e.addAllUsers(uses, found, schedules)
	var holds []projectHold
	use := uses.of(id)
	if len(use.Runs)+len(use.Queue)+len(use.Schedules) > 0 {
		holds = append(holds, projectHold{word: heldInUse})
	}
	if len(use.Unknown) > 0 {
		holds = append(holds, projectHold{heldUnknown, errors.New(firstThree(use.Unknown, " ", " There are %d more reasons."))})
	}
	if !e.projectsMayMove() {
		holds = append(holds, projectHold{heldUnknown, errMayNotMove})
	}
	if e.busy[id] > 0 {
		holds = append(holds, projectHold{word: heldBusy})
	}
	return holds
}

// projectWorks notes that a download, a push or a clone works on the folder of a
// project, until done is called. Nothing does yet: each will register here. The
// caller holds e.mu, and has checked in the same hold that the project may be used.
// done takes e.mu itself, and a second call does nothing.
func (e *engine) projectWorks(id string) (done func()) {
	if e.busy == nil {
		e.busy = map[string]int{}
	}
	e.busy[id]++
	return sync.OnceFunc(func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.busy[id]--; e.busy[id] == 0 {
			delete(e.busy, id)
		}
	})
}

// walkDevice is the device that a name in a box is on, or 0 when the system does
// not say. Tests replace it.
var walkDevice = func(_ string, info fs.FileInfo) uint64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(stat.Dev)
	}
	return 0
}

// changedAt is statChange. Tests replace it.
var changedAt = statChange

// statChange is the time of the last change of anything about a name, as the system
// writes it, or "". No program can set it, and a rename of a folder above leaves it. The
// field has another name on macOS.
func statChange(info fs.FileInfo) string {
	stat := reflect.Indirect(reflect.ValueOf(info.Sys()))
	if stat.Kind() != reflect.Struct {
		return ""
	}
	for _, name := range []string{"Ctim", "Ctimespec"} {
		if at := stat.FieldByName(name); at.IsValid() {
			return fmt.Sprint(at.Interface())
		}
	}
	return ""
}

// in is nil when the open folder is the box that NightAgent made: it has the token,
// and the folder work in it has the inode.
func (made *projectBox) in(box *os.Root) error {
	if made == nil || made.Inode == 0 {
		return errBoxOther
	}
	inode, err := inodeIn(box, made.Token)
	if err == nil && inode != made.Inode {
		err = errBoxOther
	}
	return err
}
