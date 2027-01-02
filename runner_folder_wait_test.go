package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeFolderWait is the clock, the folder and the run of one wait.
type fakeFolderWait struct {
	at     time.Duration   // the time since the wait began
	looked []time.Duration // when each look began
	// slow is how long a look takes that gets no answer.
	slow time.Duration
	// answer is what look number n finds: errFolderStuck is no answer.
	answer func(n int) (refusal, err error)
	stands func(at time.Duration) runStanding
	// canceled ends the context at that time; 0 is never.
	canceled time.Duration
	cancel   context.CancelFunc
}

// pass lets d go by, or less when the context ends before.
func (f *fakeFolderWait) pass(ctx context.Context, d time.Duration) error {
	if f.canceled > 0 && f.at+d >= f.canceled {
		f.at = f.canceled
		f.cancel()
		return ctx.Err()
	}
	f.at += d
	return nil
}

func (f *fakeFolderWait) look(ctx context.Context) (refusal, err error) {
	f.looked = append(f.looked, f.at)
	refusal, err = f.answer(len(f.looked))
	if err != nil {
		if ended := f.pass(ctx, f.slow); ended != nil {
			return nil, ended
		}
	}
	return refusal, err
}

// The wait looks at the folder again and again, never sooner than its pause,
// and ends with an answer, with the limit, with the run or with its context.
func TestFolderWaitLoop(t *testing.T) {
	const every, limit = 5 * time.Second, 15 * time.Minute
	refused := errors.New("refused")
	silent := func(int) (error, error) { return nil, errFolderStuck }
	from := func(first int, refusal error) func(int) (error, error) {
		return func(n int) (error, error) {
			if n < first {
				return nil, errFolderStuck
			}
			return refusal, nil
		}
	}
	always := func(stands runStanding) func(time.Duration) runStanding {
		return func(time.Duration) runStanding { return stands }
	}
	tests := map[string]struct {
		fake         fakeFolderWait
		refusal, err error
		looks        int
		at           time.Duration
	}{
		"an answer at the first look": {fakeFolderWait{answer: from(1, nil)}, nil, nil, 1, every},
		"an answer at the third look": {fakeFolderWait{answer: from(3, nil)}, nil, nil, 3, 3 * every},
		"an answer at the third slow look": {
			fakeFolderWait{answer: from(3, nil), slow: 2 * time.Second}, nil, nil, 3, 3*every + 4*time.Second,
		},
		"a refusal at the second look": {fakeFolderWait{answer: from(2, refused)}, refused, nil, 2, 2 * every},
		"no answer":                    {fakeFolderWait{answer: silent}, nil, errFolderWaitOver, int(limit / every), limit},
		"an answer at the last look":   {fakeFolderWait{answer: from(int(limit/every), nil)}, nil, nil, int(limit / every), limit},
		// Rounds of 7 seconds: the look at 5 + 128*7 seconds is the first one
		// after the limit, and it is the last.
		"no answer, with slow looks": {
			fakeFolderWait{answer: silent, slow: 2 * time.Second}, nil, errFolderWaitOver, 129, 903 * time.Second,
		},
		"paused for longer than the limit, then an answer": {
			fakeFolderWait{answer: from(2, nil), stands: func(at time.Duration) runStanding {
				if at > every && at <= 2*limit {
					return standsPaused
				}
				return standsGoOn
			}}, nil, nil, 2, 2*limit + every,
		},
		"paused, then the whole limit without an answer": {
			fakeFolderWait{answer: silent, stands: func(at time.Duration) runStanding {
				if at <= limit {
					return standsPaused
				}
				return standsGoOn
			}}, nil, errFolderWaitOver, int(limit / every), 2 * limit,
		},
		"paused until the run stops": {
			fakeFolderWait{answer: from(1, nil), stands: func(at time.Duration) runStanding {
				if at < 2*limit {
					return standsPaused
				}
				return standsStopped
			}}, nil, errFolderWaitStopped, 0, 2 * limit,
		},
		"stopped before a look":     {fakeFolderWait{answer: from(1, nil), stands: always(standsStopped)}, nil, errFolderWaitStopped, 0, every},
		"canceled during the pause": {fakeFolderWait{answer: from(3, nil), canceled: 12 * time.Second}, nil, context.Canceled, 2, 12 * time.Second},
		"canceled during a look": {
			fakeFolderWait{answer: silent, slow: 2 * time.Second, canceled: 6 * time.Second}, nil, context.Canceled, 1, 6 * time.Second,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fake, began := test.fake, time.Date(2026, 1, 2, 1, 2, 3, 0, time.UTC)
			fake.cancel = cancel
			if fake.stands == nil {
				fake.stands = always(standsGoOn)
			}
			wait := folderWait{every: every, limit: limit, sleep: fake.pass, look: fake.look,
				now:    func() time.Time { return began.Add(fake.at) },
				stands: func() runStanding { return fake.stands(fake.at) }}
			refusal, err := wait.run(ctx)
			if !errors.Is(err, test.err) || (err == nil) != (test.err == nil) || refusal != test.refusal {
				t.Errorf("the wait gave %v and %v, want %v and %v", refusal, err, test.refusal, test.err)
			}
			if len(fake.looked) != test.looks || fake.at != test.at {
				t.Errorf("%d looks in %s, want %d in %s", len(fake.looked), fake.at, test.looks, test.at)
			}
			before := time.Duration(0)
			for _, at := range fake.looked {
				if at-before < every {
					t.Errorf("a look at %s came %s after the one before", at, at-before)
				}
				before = at
			}
		})
	}
}
