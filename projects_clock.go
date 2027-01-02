package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"time"
)

// A temporary project ends after its days without activity. An hourly sweep
// measures its folders and begins a warning before the end. This release only
// warns: nothing here moves, deletes or writes anything in a folder of a project.
// Every doubt leads to no warning, never to an earlier end.

const clockDay = 24 * time.Hour

// projectsMayMove says whether NightAgent may move or delete the folder of a
// project now: only in the service, when the queue and the schedules have loaded
// and nothing of them, of the projects or of the runs is in doubt. Else a project
// could go that something still uses. The sweep, the trash, the deletion, their
// recovery at a start and the low-disk rule must all ask it, and ask it again in
// the hold of e.mu that saves the state before the move. run-now has a loop too,
// and the loop of the service begins before the schedules have loaded. The caller
// holds e.mu.
func (e *engine) projectsMayMove() bool {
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

type projectSize struct {
	bytes, files int64
	newest       time.Time
}

// projectWalk measures a box through its open root. clock tells the time of what
// was changed just now.
type projectWalk struct {
	ctx   context.Context
	box   *os.Root
	clock func() time.Time
	size  projectSize
}

// measureProject measures the box of a project, but not longer than
// projectMeasureTime and not after a stop of the service. An error gives no part
// of a size.
func (e *engine) measureProject(p project, clock func() time.Time) (projectSize, error) {
	ctx, cancel := context.WithTimeout(context.Background(), projectMeasureTime)
	defer cancel()
	go func() {
		select {
		case <-e.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	var size projectSize
	if err := projectMeasures.answer(ctx, p.Path, func() (err error) { size, err = sizeOfBox(ctx, p, clock); return err }); err != nil {
		return projectSize{}, err // size belongs to the walk, which can still run
	}
	return size, nil
}

// sizeOfBox walks the folders work and context of a box that is still ours, also
// after the walk. The box itself has the time when one of them was taken away.
func sizeOfBox(ctx context.Context, p project, clock func() time.Time) (projectSize, error) {
	if err := checkMadeFolder(p); err != nil {
		return projectSize{}, err
	}
	box, err := os.OpenRoot(filepath.Dir(p.Path))
	if err != nil {
		return projectSize{}, err
	}
	defer func() { _ = box.Close() }() // it was only read
	info, err := box.Lstat(".")
	if err != nil {
		return projectSize{}, err
	}
	w := &projectWalk{ctx: ctx, box: box, clock: clock}
	w.saw(info.ModTime())
	for _, name := range []string{boxWork, boxContext} {
		if _, err = box.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err = w.look(name); err != nil {
			return projectSize{}, err
		}
	}
	return w.size, checkMadeFolder(p)
}

func (w *projectWalk) saw(at time.Time) {
	if at = roundedUp(at); at.After(w.size.newest) {
		w.size.newest = at
	}
}

// look counts a name and all below it. A link is not followed, and only a folder
// is opened. A name that is gone was changed just now.
func (w *projectWalk) look(name string) error {
	if err := errors.Join(w.ctx.Err(), projectWalked(name)); err != nil {
		return err
	}
	info, err := w.box.Lstat(name)
	var names []string
	if err == nil && info.IsDir() {
		names, err = w.names(name)
	}
	if errors.Is(err, fs.ErrNotExist) {
		w.saw(w.clock())
		return nil
	}
	if err != nil {
		return err
	}
	w.saw(info.ModTime())
	if !info.IsDir() {
		w.size.files++
	}
	if info.Mode().IsRegular() { // a link and a device have a size too
		w.size.bytes += info.Size()
	}
	for _, below := range names {
		if err = w.look(filepath.Join(name, below)); err != nil {
			return err
		}
	}
	return nil
}

func (w *projectWalk) names(name string) ([]string, error) {
	folder, err := w.box.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0) // it can be a pipe by now
	if err != nil {
		return nil, err
	}
	names, err := folder.Readdirnames(-1)
	return names, errors.Join(err, folder.Close())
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
	next.TriedAt = at
	if failed == nil {
		next.MeasuredAt, next.Bytes, next.Files, next.Newest = &at, size.bytes, size.files, &size.newest
	}
	return &next
}

// projectEnd is when a temporary project ends, by what is known of it.
type projectEnd struct {
	raw     time.Time // the last activity as it is written somewhere
	ahead   bool      // raw is more than a day ahead, so it proves nothing and the rest is empty
	last    time.Time // raw, but not after now
	warns   time.Time // when the time of the warning begins
	expires time.Time
}

func (p project) end(now time.Time, warnDays int) projectEnd {
	raw := p.Created
	for _, at := range []*time.Time{&p.Edited, p.LastRunAt, p.newest()} {
		if at != nil && at.After(raw) {
			raw = *at
		}
	}
	end := projectEnd{raw: roundedUp(raw)}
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
// none, and neither is one that was given for a longer warn_days.
func (p project) standing(end projectEnd, now time.Time, warnDays int) *projectWarning {
	if p.Clock == nil || p.Clock.Warning == nil || end.ahead || now.Before(end.warns) {
		return nil
	}
	w, soon := p.Clock.Warning, now.Add(time.Hour)
	if end.raw.After(w.Last) || warnDays < w.Days || now.Sub(w.SeenAt) > clockDay || w.SeenAt.After(soon) || w.At.After(soon) {
		return nil
	}
	return w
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

// judged is the clock after a sweep at now, and whether a warning begins. When the
// last measurement failed none begins, and SeenAt of one that does not count any
// more stays, so that a new one begins as soon as a measurement works.
func (p project) judged(now time.Time, warnDays int) (next *projectClock, begins bool) {
	if p.Clock == nil {
		return nil, false
	}
	clock, end, at := *p.Clock, p.end(now, warnDays), now.UTC().Truncate(time.Second)
	switch w := p.standing(end, now, warnDays); {
	case end.ahead || now.Before(end.warns):
		clock.Warning = nil
	case w != nil:
		seen := *w
		seen.SeenAt = at
		clock.Warning = &seen
	case !clock.failed():
		clock.Warning, begins = &projectWarning{At: at, SeenAt: at, Days: warnDays, Last: end.raw}, true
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

// sweepAllowed asks projectsMayMove, and is false after a stop of the service.
func (e *engine) sweepAllowed() (allowed bool, warnDays int) {
	select {
	case <-e.stop:
		return false, 0
	default:
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.projectsMayMove(), e.s.integer("projects", "warn_days")
}

// sweepProjects looks at each temporary project by itself. now is when the sweep
// began: a slow disk makes it later for the next project. The caller does not
// hold e.mu.
func (e *engine) sweepProjects(now time.Time) {
	began := time.Now()
	clock := func() time.Time { return now.Add(sweepTook(began)) }
	disk, err := e.projectsNow()
	if err != nil {
		return // the log has it, and nothing changes until a restart
	}
	for _, p := range disk.Projects {
		if allowed, _ := e.sweepAllowed(); !allowed {
			return
		}
		if p.isTemporary() {
			e.sweepProject(p, clock)
		}
	}
}

// sweepProject measures a project when that is due, and then judges the entry as
// it is by then, so that an edit or a run during the walk counts.
func (e *engine) sweepProject(p project, clock func() time.Time) {
	var (
		size   projectSize
		failed error
		warned project
		at     time.Time
		days   int
		begins bool
	)
	measured := p.Clock.measureDue(clock())
	if measured {
		size, failed = e.measureProject(p, clock)
	}
	_, err := e.changeProjects("sweep", func(disk projectsDisk) (projectsDisk, error) {
		allowed, warnDays := e.sweepAllowed()
		i := slices.IndexFunc(disk.Projects, func(q project) bool { return q.ID == p.ID && q.isTemporary() && q.Box.Token == p.Box.Token })
		if !allowed || i < 0 {
			return disk, errNotSaved
		}
		at, days, warned = clock(), warnDays, disk.Projects[i]
		if measured {
			warned.Clock = warned.Clock.tried(at.UTC().Truncate(time.Second), size, failed)
		}
		if warned.Clock, begins = warned.judged(at, days); reflect.DeepEqual(warned.Clock, disk.Projects[i].Clock) {
			return disk, errNotSaved
		}
		disk.Projects = slices.Clone(disk.Projects)
		disk.Projects[i] = warned
		return disk, nil
	})
	if err == nil && begins { // project.save_failed says an error
		emitProjectExpiring(warned, at, days)
	}
}
