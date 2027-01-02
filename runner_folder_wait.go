package main

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// A session that goes on writes to the folder it was told. When that folder
// does not answer, its step waits for it, because a Retry would start the
// prompt over. The wait is a part of the attempt: the step stays "running",
// with its lane, its session and its attempt number, and run.json has no more
// than the notes of it.

// folderWaitEvery is the time between two looks, and folderWaitLimit how long a
// step waits. A usage limit is asked again every 5 minutes (budget.retry_minutes),
// and the retries of a failed attempt are over after about 2. A NAS or a share
// that restarts needs several minutes, and the step holds a lane meanwhile, so
// the wait has to end. Tests shorten both.
var (
	folderWaitEvery = 5 * time.Second
	folderWaitLimit = 15 * time.Minute
)

var (
	errFolderWaitOver    = errors.New("the output folder did not answer in time")
	errFolderWaitStopped = errors.New("the stop time came while the step waited for its output folder")
)

// folderWaitNote is the note of the wait in run.json. The timeline of the report
// knows the wait by it, because the step is "running" before and after.
const folderWaitNote = "Waiting for the output folder: it does not answer"

// runStanding is what a run says to a step of it that waits for its folder.
type runStanding int

const (
	standsGoOn runStanding = iota
	standsPaused
	standsStopped
)

// folderWait is the loop of the wait, without an engine and without a clock of
// its own.
type folderWait struct {
	every, limit time.Duration
	now          func() time.Time
	sleep        func(context.Context, time.Duration) error
	look         func(context.Context) (refusal, err error)
	stands       func() runStanding
}

// run waits until the folder answers, with its refusal if it has one. It ends
// with errFolderWaitOver after the limit, with errFolderWaitStopped after the
// stop time of the run, and with the error of ctx. The time of a paused run
// does not count. The limit is asked only after a look, so that there is always
// one after it.
func (w folderWait) run(ctx context.Context) (refusal, err error) {
	waited, last := time.Duration(0), w.now()
	for {
		if err := w.sleep(ctx, w.every); err != nil {
			return nil, err
		}
		stands, now := w.stands(), w.now()
		since := now.Sub(last)
		last = now
		switch stands {
		case standsStopped:
			return nil, errFolderWaitStopped
		case standsPaused:
			continue
		}
		waited += since
		refusal, err := w.look(ctx)
		switch {
		case err == nil:
			return refusal, nil
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case waited >= w.limit:
			return nil, errFolderWaitOver
		}
	}
}

// waitForFolder waits for the folder of a session that goes on. nil means that
// the folder is fine and the attempt goes on.
func (e *engine) waitForFolder(ctx context.Context, s *settings, j job, in attemptInput, place outputPlace) error {
	began := time.Now()
	if err := e.beginFolderWait(ctx, j, in, place, began); err != nil {
		return err
	}
	wait := folderWait{every: folderWaitEvery, limit: folderWaitLimit, now: time.Now, sleep: sleepUntilDone,
		look: func(ctx context.Context) (refusal, err error) {
			once, done := context.WithTimeout(ctx, folderCheckTime)
			defer done()
			return lookAtOutputDir(once, s, place.top(), place.refusal)
		},
		stands: func() runStanding { return e.runStands(j.run) }}
	refusal, err := wait.run(ctx)
	switch {
	case errors.Is(err, errFolderWaitOver):
		return fmt.Errorf("%s, because its output folder (%s) did not answer for %s: check that the disk or the network share is there%s", place.stopped(), place.named(), spelledTime(folderWaitLimit), place.wayOut())
	case err != nil:
		return err
	case refusal != nil:
		return place.refused(refusal)
	}
	return e.endFolderWait(ctx, j, in, place, began)
}

// beginFolderWait says that the step waits, in run.json first.
func (e *engine) beginFolderWait(ctx context.Context, j job, in attemptInput, place outputPlace, now time.Time) error {
	return e.noteFolderWait(ctx, j, in, true, now, func(p *step) change {
		return change{
			event: stepFolderWaiting, note: folderWaitNote,
			message: fmt.Sprintf("%s is waiting for the folder %s, which does not answer. It looks again every %s, for at most %s", stepTitle(p), place.dir, spelledTime(folderWaitEvery), spelledTime(folderWaitLimit)),
			fields:  fields{"dir": place.dir, "limit_s": int(folderWaitLimit.Seconds()), "err": "the output folder " + place.silence()},
		}
	})
}

// endFolderWait says that the folder answers and the step goes on.
func (e *engine) endFolderWait(ctx context.Context, j job, in attemptInput, place outputPlace, began time.Time) error {
	now := time.Now()
	return e.noteFolderWait(ctx, j, in, false, now, func(p *step) change {
		return change{
			event: stepFolderAnswered, note: "The output folder answers again",
			message: fmt.Sprintf("%s goes on with its session, because the folder %s answers again", stepTitle(p), place.dir),
			fields:  fields{"waited_s": secondsSince(began, now)},
		}
	})
}

// noteFolderWait writes that a step begins or ends to wait. The step is at work
// before and after it. One that was canceled meanwhile, or that NightAgent
// stops, is left as it is, and the attempt ends. So does one that cannot be saved.
func (e *engine) noteFolderWait(ctx context.Context, j job, in attemptInput, waits bool, now time.Time, words func(*step) change) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(j.run)
	p := r.getStep(j.step)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case p.Status != "running":
		return context.Canceled
	}
	if waits {
		e.folderWaits[j] = true
	} else {
		delete(e.folderWaits, j)
	}
	c := words(p)
	save := func() error { return e.persist(r) }
	if !transition(r, p, change{event: c.event, state: "running", note: c.note, message: c.message, fields: c.fields, save: save}, now) {
		in.cancel(errStateNotSaved)
		return errStateNotSaved
	}
	return nil
}

// runStands is how the run stands for a step of it that waits. The stop time
// comes first, as it does in advance: it ends the wait of a paused run too.
func (e *engine) runStands(id string) runStanding {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(id)
	switch {
	case !r.Stop.IsZero() && !time.Now().Before(r.Stop):
		return standsStopped
	case r.Paused:
		return standsPaused
	}
	return standsGoOn
}

// sleepUntilDone waits for d, or until ctx ends, which is its error.
func sleepUntilDone(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// spelledTime is a time in a sentence, such as "15 minutes" or "5 seconds".
func spelledTime(d time.Duration) string {
	switch {
	case d >= time.Minute && d%time.Minute == 0:
		return plural(int(d/time.Minute), "minute", "minutes")
	case d >= time.Second && d%time.Second == 0:
		return plural(int(d/time.Second), "second", "seconds")
	}
	return d.String()
}
