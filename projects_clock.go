package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"time"
)

// A temporary project ends after its days without activity. An hourly sweep
// measures its box and begins a warning before the end. When the time is over it asks
// what holds the project (projects_held.go), and moves its folder to the trash when
// nothing does (projects_trash.go). After its days in the trash the folder is deleted
// (projects_delete.go).
// Every doubt leads to no warning, never to an earlier end.

const (
	clockDay   = 24 * time.Hour
	clockPause = 2 * time.Hour // a longer time without a sweep, which comes each hour, is a stop
	walkNames  = 1024          // how many names of a folder a walk reads at a time
	walkPath   = 4096          // the longest path in a walk, which keeps a folder open at each level
)

// projectsMayMove says whether NightAgent may move or delete the folder of a
// project now: only in the service, until the engine is told to stop, when the queue
// and the schedules have loaded and nothing of them, of the projects or of the runs
// is in doubt. Else a project could go that something still uses. The sweep, the
// trash, the deletion, their recovery at a start and the low-disk rule must all ask
// it, and ask it again in the hold of e.mu that saves the state before the move.
// run-now has a loop too, and the loop of the service begins before the schedules
// have loaded.
//
// It is necessary and not enough, because it knows only the last scan. A scan closes
// it when the folder of the schedules was swapped for one that is empty or lacks a
// schedule that NightAgent knows. But one that has them all is taken, a swap between
// two scans is not seen, and a scan can hang. So whoever moves must also check
// what uses the project with the files of the schedules held, in one hold of e.mu
// with the save, as saveUnused does (heldNow). The caller holds e.mu.
func (e *engine) projectsMayMove() bool {
	select {
	case <-e.stop:
		return false
	default:
	}
	r := e.recurring
	if e.mode != "serve" || e.queue == nil || e.queueFault != nil || e.projectsFault != nil || e.fault != nil || r == nil {
		return false
	}
	return !r.lastScan.IsZero() && r.scanned.Equal(r.lastScan) && r.outage == nil && !r.away
}

var (
	projectMeasureTime = 60 * time.Second // of one measurement; tests shorten it
	// projectMeasures is not projectChecks or folderWork: a long walk must not
	// make a look at the folder or a Retry wait.
	projectMeasures = &folderGate{}
	projectWalked   = func(name string) error { return nil } // a test hook: a walk is about to look at this name
	sweepTook       = time.Since                             // how long a sweep has run; tests replace it
)

// bareNames are together in the folder of every git repository, also in one without a
// name .git.
var bareNames = []string{"HEAD", "objects", "refs"}

type projectSize struct {
	bytes, files int64
	newest       time.Time
}

// boxWalk is what a walk of a box found. After an error it has no size and no
// print, but what it noted before that counts.
type boxWalk struct {
	size projectSize
	// print changes with the name, the mode, the size, the times or the inode of
	// anything below the box. The box itself is not in it, because a rename changes
	// its time, and neither is its token.
	print      string
	repository bool // there is a name .git, or a folder that is a bare repository
	otherDisk  bool // there is a folder on another device than the box
	err        error
}

// projectWalk measures a box through its open root. clock tells the time of what
// was changed just now.
type projectWalk struct {
	ctx    context.Context
	box    *os.Root
	clock  func() time.Time
	device uint64 // of the box itself
	found  boxWalk
	// sum is the sum of all names by XOR, so that the order of the names does not
	// matter and a large project needs no more memory. names counts them.
	sum   [sha256.Size]byte
	names uint64
}

// inMeasureTime runs do, one at a time for each key, but not longer than
// projectMeasureTime and not after a stop of the service. What do sets may be read
// only when it returns nil, because do can go on after an error.
func (e *engine) inMeasureTime(key string, do func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), projectMeasureTime)
	defer cancel()
	stop := e.stop
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	return projectMeasures.answer(ctx, key, func() error { return do(ctx) })
}

// walkInTime is a walk of the box of a project in the time of a measurement.
func (e *engine) walkInTime(p project, do func(context.Context) boxWalk) boxWalk {
	var walk boxWalk
	if err := e.inMeasureTime(p.Path, func(ctx context.Context) error { walk = do(ctx); return nil }); err != nil {
		return boxWalk{err: err} // walk belongs to the one that can still run
	}
	return walk
}

// measureProject measures the box of a project. An error gives no part of a size.
func (e *engine) measureProject(p project, clock func() time.Time) (projectSize, error) {
	walk := e.walkInTime(p, func(ctx context.Context) boxWalk { return walkPlaced(ctx, p, clock) })
	return walk.size, walk.err
}

// walkPlaced walks the box of a project where projects.json says it is, without a
// look at the mark of the projects folder.
func walkPlaced(ctx context.Context, p project, clock func() time.Time) boxWalk {
	projects := filepath.Dir(filepath.Dir(p.Path))
	if p.Path != filepath.Join(projects, p.ID, boxWork) {
		return boxWalk{err: errBoxOther}
	}
	root, err := os.OpenRoot(projects)
	if err != nil {
		return boxWalk{err: err}
	}
	defer func() { _ = root.Close() }() // it was only read
	return walkIn(ctx, root, p, clock)
}

// walkIn walks the box of a project in the open projects folder, and looks at its
// path again after that: another projects folder can be there by then.
func walkIn(ctx context.Context, root *os.Root, p project, clock func() time.Time) boxWalk {
	walk := walkBox(ctx, root, p.ID, p.Box, clock)
	if walk.err != nil {
		return walk
	}
	return walk.failed(checkMadeFolder(p))
}

// failed is the walk after this error, or the walk itself without one.
func (b boxWalk) failed(err error) boxWalk {
	if err == nil {
		return b
	}
	return boxWalk{repository: b.repository, otherDisk: b.otherDisk, err: err}
}

// walkBox walks all of the box with this name in root, but for its token, when it is
// still ours, also after the walk. The box itself has the time when something in it
// was taken away.
func walkBox(ctx context.Context, root *os.Root, name string, made *projectBox, clock func() time.Time) boxWalk {
	box, err := openBox(root, name)
	if err != nil {
		return boxWalk{err: err}
	}
	defer func() { _ = box.Close() }() // it was only read
	if err = made.in(box); err != nil {
		return boxWalk{err: err}
	}
	info, err := box.Lstat(".")
	if err != nil {
		return boxWalk{err: err}
	}
	w := &projectWalk{ctx: ctx, box: box, clock: clock, device: walkDevice(".", info)}
	w.saw(info.ModTime())
	if err = w.below("."); err == nil {
		err = errors.Join(made.in(box), stillAt(root, name, box))
	}
	w.found.print = fmt.Sprintf("%x%016x", w.sum, w.names)
	return w.found.failed(err)
}

func (w *projectWalk) saw(at time.Time) {
	if at = roundedUp(at); at.After(w.found.size.newest) {
		w.found.size.newest = at
	}
}

// note adds a name to the print.
func (w *projectWalk) note(name string, info fs.FileInfo) {
	size := int64(0)
	if info.Mode().IsRegular() {
		size = info.Size()
	}
	at := info.ModTime()
	one := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d %d %d %d %d %s", name, info.Mode(), size, at.Unix(), at.Nanosecond(), inodeOf(info), changedAt(info)))
	for i := range one {
		w.sum[i] ^= one[i]
	}
	w.names++
}

// look counts a name and all below it. A link is not followed, and only a folder
// is opened. A name that is gone, or a folder that became a file, was changed just
// now.
func (w *projectWalk) look(name string) error {
	if err := errors.Join(w.ctx.Err(), projectWalked(name)); err != nil {
		return err
	}
	if len(name) > walkPath {
		return syscall.ENAMETOOLONG
	}
	info, err := w.box.Lstat(name)
	if err == nil {
		w.saw(info.ModTime())
		w.note(name, info)
		if info.Mode().IsRegular() { // a link and a device have a size too
			w.found.size.bytes += info.Size()
		}
		if info.IsDir() { // on an overlay a file can have another device than its folder
			w.found.otherDisk = w.found.otherDisk || walkDevice(name, info) != w.device
			err = w.below(name)
		} else {
			w.found.size.files++
		}
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		w.saw(w.clock())
		return nil
	}
	return err
}

// below looks at the names in a folder, a part of them at a time: there can be
// millions, and they can come and go meanwhile.
func (w *projectWalk) below(name string) (err error) {
	folder, err := w.box.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0) // it can be a pipe by now
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, folder.Close()) }()
	bare := 0
	for {
		names, err := folder.Readdirnames(walkNames)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, next := range names {
			if name == "." && next == boxToken {
				continue
			}
			if slices.Contains(bareNames, next) {
				bare++
			}
			w.found.repository = w.found.repository || bare == len(bareNames) || strings.EqualFold(next, ".git")
			if err = w.look(filepath.Join(name, next)); err != nil {
				return err
			}
		}
	}
}

// measureDue says whether the folders are to be measured: once a day, and again
// when the clock went back behind the last try.
func (c *projectClock) measureDue(now time.Time) bool {
	return c == nil || now.Sub(c.TriedAt) >= clockDay || c.TriedAt.After(now)
}

// failed says that the last try to measure did not work, or that there was none.
func (c *projectClock) failed() bool {
	return c == nil || c.MeasuredAt == nil || !c.MeasuredAt.Equal(c.TriedAt)
}

// tried is the clock after a try to measure. One that failed keeps what was known.
func (c *projectClock) tried(at time.Time, size projectSize, failed error) *projectClock {
	if c == nil {
		c = &projectClock{}
	}
	next := *c
	next.TriedAt, next.Why = at, measureWhy(failed)
	if failed == nil {
		next.MeasuredAt, next.Bytes, next.Files, next.Newest = &at, size.bytes, size.files, &size.newest
	}
	return &next
}

// measureWhy is the word for why a try to measure failed, or "" when it worked.
func measureWhy(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded): // also errFolderStuck
		return "time"
	case errors.Is(err, errBoxOther), errors.Is(err, errBoxMissing), errors.Is(err, fs.ErrNotExist):
		return "replaced"
	}
	return "unreadable"
}

// projectEnd is when a temporary project ends, by what is known of it.
type projectEnd struct {
	raw     time.Time // the last activity as it is written somewhere
	ahead   bool      // raw is more than a day ahead, so it proves nothing and the rest is empty
	last    time.Time // raw, but not after now
	warns   time.Time // when the time of the warning begins
	expires time.Time
}

// lastActivity is the last activity as it is written somewhere.
func (p project) lastActivity() time.Time {
	raw := p.Created
	for _, at := range []*time.Time{&p.Edited, p.LastRunAt, p.newest()} {
		if at != nil && at.After(raw) {
			raw = *at
		}
	}
	return roundedUp(raw)
}

func (p project) end(now time.Time, warnDays int) projectEnd {
	end := projectEnd{raw: p.lastActivity()}
	if end.raw.After(now.Add(clockDay)) {
		end.ahead = true
		return end
	}
	end.last = end.raw
	if end.last.After(now) {
		end.last = roundedUp(now)
	}
	end.expires = end.last.AddDate(0, 0, p.Temporary.Days)
	end.warns = end.expires.AddDate(0, 0, -warnDays)
	return end
}

func (p project) newest() *time.Time {
	if p.Clock == nil {
		return nil
	}
	return p.Clock.Newest
}

// standing is the warning that still counts, or nil. One that ended, or that
// nobody could see for a day because NightAgent was off or the clock jumped, is
// none, and neither is one that was given for a longer warn_days. After a shorter
// stop it began later by that time, in which nobody could see it either. One with a
// start that no sweep wrote is none.
func (p project) standing(end projectEnd, now time.Time, warnDays int) *projectWarning {
	if p.Clock == nil || p.Clock.Warning == nil || end.ahead || now.Before(end.warns) {
		return nil
	}
	w, soon, unseen := *p.Clock.Warning, now.Add(time.Hour), now.Sub(p.Clock.Warning.SeenAt)
	if end.raw.After(w.Last) || warnDays < w.Days || unseen > clockDay || w.SeenAt.After(soon) || w.At.After(soon) || !w.startFits() {
		return nil
	}
	if unseen > clockPause {
		w.At = roundedUp(w.At.Add(unseen))
	}
	return &w
}

// startFits says whether a sweep can have written the start of the warning. A file
// that was edited by hand can have none, or any other, and the end could then be in
// the past. Without the last activity nothing says which start is too early. That
// activity is at most a day ahead when a warning begins. When the clock went back by
// up to an hour, a sweep saves a start that is later than SeenAt, and the rounding
// after a stop adds a second: the minute is enough for sixty stops in a row without
// an hourly sweep between them.
func (w projectWarning) startFits() bool {
	return !w.At.IsZero() && !w.Last.IsZero() && !w.At.Before(w.Last.Add(-clockDay)) && !w.At.After(w.SeenAt.Add(time.Hour+time.Minute))
}

// trashAt is when the project can go to the trash at the earliest: a whole
// warning comes first, which begins now when none stands.
func (p project) trashAt(end projectEnd, now time.Time, warnDays int) time.Time {
	at := roundedUp(now)
	if w := p.standing(end, now, warnDays); w != nil {
		at = w.At
	}
	if at = at.AddDate(0, 0, warnDays); at.Before(end.expires) {
		return end.expires
	}
	return at
}

// ended says that a whole warning has passed and the time of the project is over.
func (p project) ended(now time.Time, warnDays int) bool {
	end := p.end(now, warnDays)
	return p.standing(end, now, warnDays) != nil && !now.Before(p.trashAt(end, now, warnDays))
}

// judged is the clock after a sweep at now, and whether a warning begins. When the
// last measurement failed none begins, and SeenAt of one that does not count any
// more stays, so that a new one begins as soon as a measurement works. What held the
// project is forgotten when its time is not over, so that a later end tells it again.
func (p project) judged(now time.Time, warnDays int) (next *projectClock, begins bool) {
	if p.Clock == nil {
		return nil, false
	}
	clock, end, at := *p.Clock, p.end(now, warnDays), now.UTC().Truncate(time.Second)
	switch w := p.standing(end, now, warnDays); {
	case end.ahead || now.Before(end.warns):
		clock.Warning = nil
	case w != nil:
		w.SeenAt = at
		clock.Warning = w
	case !clock.failed():
		clock.Warning, begins = &projectWarning{At: at, SeenAt: at, Days: warnDays, Last: end.raw}, true
	}
	if p.Clock = &clock; !p.ended(now, warnDays) {
		clock.Held = nil
	}
	return &clock, begins
}

// sweepDue says whether a sweep is to begin, and notes that it does. The first one
// comes as soon as projectsMayMove allows it. The caller holds e.mu.
func (e *engine) sweepDue(now time.Time) bool {
	if e.sweeping || now.Sub(e.sweptAt) < time.Hour || !e.projectsMayMove() {
		return false
	}
	e.sweeping, e.sweptAt = true, now
	return true
}

func (e *engine) sweepEnded() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sweeping = false
}

// sweepAllowed asks projectsMayMove. It gives e.mu back before the save, which is
// right only for a warning: a move must ask in the hold of e.mu that saves.
func (e *engine) sweepAllowed() (allowed bool, warnDays int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.projectsMayMove(), warnDaysOf(e.s)
}

// sweepProjects ends the moves that were cut short, looks at each temporary project by
// itself, and then at the trash. now is when the sweep began: a slow disk makes it later for the
// next project. The caller does not hold e.mu.
func (e *engine) sweepProjects(now time.Time) {
	began := time.Now()
	clock := func() time.Time { return now.Add(sweepTook(began)) }
	e.endMoves(clock)
	disk, err := e.projectsNow()
	if err != nil {
		return // the log has it, and nothing changes until a restart
	}
	for _, p := range disk.Projects {
		if allowed, _ := e.sweepAllowed(); !allowed {
			return
		}
		if p.isTemporary() {
			e.sweepProject(p, clock, p.Clock.measureDue(clock()))
		}
	}
	e.sweepTrash(clock)
}

// sweepProject measures a project when that is asked, and then judges the entry as it
// is by then, so that an edit or a run during the walk counts. When its time is over
// it looks for all that holds the project, and that walk is a measurement too: an
// activity that it finds ends the warning. When nothing holds the project, its folder
// goes to the trash, and what held it before is forgotten only then. When such a walk
// fails, it is a failed try only when one was asked. A warning begins only on a
// measurement of this sweep: without one it measures and judges again. That second
// time a try is always noted, so there is no third one.
func (e *engine) sweepProject(p project, clock func() time.Time, measure bool) {
	var (
		check         projectCheck
		swept         project
		news          []projectHold
		at            time.Time
		days          int
		begins, saved bool
		goes          bool
	)
	_, warnDays := e.sweepAllowed()
	ended := p.ended(clock(), warnDays)
	switch {
	case ended:
		check = e.projectHeld(p, false, clock)
		measure = measure || check.err == nil
	case measure:
		check.size, check.err = e.measureProject(p, clock)
	}
	_, err := e.changeProjects("sweep", func(disk projectsDisk) (projectsDisk, error) {
		allowed, warnDays := e.sweepAllowed()
		i := slices.IndexFunc(disk.Projects, func(q project) bool { return q.ID == p.ID && q.isTemporary() && q.Box.Token == p.Box.Token })
		if !allowed || i < 0 {
			return disk, errNotSaved
		}
		at, days, swept = clock(), warnDays, disk.Projects[i]
		if measure {
			swept.Clock = swept.Clock.tried(at.UTC().Truncate(time.Second), check.size, check.err)
		}
		swept.Clock, begins = swept.judged(at, days)
		if ended && swept.ended(at, days) {
			if goes = len(check.holds) == 0; !goes {
				news = check.notIn(swept.Clock.Held)
				swept.Clock = swept.Clock.heldBy(check.words())
			}
		}
		if begins && !measure || reflect.DeepEqual(swept.Clock, disk.Projects[i].Clock) {
			return disk, errNotSaved
		}
		disk.Projects, saved = slices.Clone(disk.Projects), true
		disk.Projects[i] = swept
		return disk, nil
	})
	switch {
	case err != nil: // project.save_failed says it
		return
	case begins && !measure:
		e.sweepProject(p, clock, true)
		return
	case saved && measure && check.err != nil:
		emitProjectMeasureFailed(swept, check.err)
	case saved && begins:
		emitProjectExpiring(swept, at, days)
	}
	for _, hold := range news {
		emitProjectHeld(swept, hold)
	}
	if goes {
		e.trashSwept(swept, check, clock)
	}
}

// heldBy is the clock with what holds the project now.
func (c *projectClock) heldBy(words []string) *projectClock {
	next := *c
	next.Held = words
	return &next
}
