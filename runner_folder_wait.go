package main

import (
	"context"
	"errors"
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

func (w folderWait) run(ctx context.Context) (refusal, err error) { return nil, nil }
