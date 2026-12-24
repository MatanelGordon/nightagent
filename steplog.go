package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The step log keeps what a harness printed, as it always did. Beside it a
// .times file gets "<offset> <unix ms>" for each line, so every line of a
// session has the time NightAgent received it. An attempt may add at most
// logs.step_max_mb, and the logs of old runs are removed after
// logs.step_keep_days. See section 7 of the specification.

// outputState is step.Output in run.json: the step log was cut at its limit or removed.
type outputState struct {
	State    string    `json:"state"` // cut or removed
	At       time.Time `json:"at"`
	LimitMB  int       `json:"limit_mb,omitempty"`
	KeepDays int       `json:"keep_days,omitempty"`
}

// stepLog writes the lines of one attempt.
type stepLog struct {
	mu        sync.Mutex
	out       io.Writer // the step log
	times     io.Writer // its times, or nil when they cannot be written
	files     []*os.File
	path      string
	at        where
	source    string // the source of the step, for its records
	limit     int64  // what this attempt may add, 0 for no limit
	added     int64
	offset    int64 // where the next line begins
	last      int64 // the time of the last line, so that no time goes back
	cut       bool  // the limit was reached
	lost      int   // lines that could not be written to the step log
	lostTimes int   // lines whose time could not be written
	failure   error // the first error
	now       func() time.Time
}

// stepLogOutput is where a step log writes. Tests put a failing writer in between.
var stepLogOutput = func(f *os.File) io.Writer { return f }

// timesPath is the file of the times beside a step log.
func timesPath(log string) string { return strings.TrimSuffix(log, ".log") + ".times" }

// openStepLog opens a step log for one attempt, which may add limit bytes, or
// any amount with 0.
func openStepLog(path string, limit int64, at where) (*stepLog, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	l := &stepLog{out: stepLogOutput(f), files: []*os.File{f}, path: path, at: at, limit: limit, offset: info.Size(), now: time.Now}
	l.last = lastTime(timesPath(path))
	times, err := os.OpenFile(timesPath(path), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		l.failure = err
		return l, nil
	}
	l.times = times
	l.files = append(l.files, times)
	return l, nil
}

// lastTime is the time of the last line of an earlier attempt, or 0.
func lastTime(path string) int64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0
	}
	tail := make([]byte, 64)
	n, _ := f.ReadAt(tail, max(0, info.Size()-int64(len(tail))))
	lines := strings.Split(strings.TrimSpace(string(tail[:n])), "\n")
	var offset, ms int64
	fmt.Sscanf(lines[len(lines)-1], "%d %d", &offset, &ms)
	return ms
}

// stepLogNoteChars is the most of one of NightAgent's own texts that a step
// log keeps after the limit of the attempt.
const stepLogNoteChars = 2000

// write adds a line, or several when the text holds newlines, as an error of
// Git can: each gets its own time. When the limit of the attempt is reached,
// one line says so and the rest of the attempt's output is not stored.
// NightAgent's own lines still are, such as why the attempt failed (7.3 limits
// the output), cut to stepLogNoteChars.
func (l *stepLog) write(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	own := strings.HasPrefix(line, "[NightAgent] ")
	if l.cut && !own {
		return
	}
	text := line + "\n"
	if !l.cut && l.limit > 0 && l.added+int64(len(text)) > l.limit {
		l.cut = true
		l.put(fmt.Sprintf("[NightAgent] This attempt reached the limit of %s for its output, so the rest of it is not stored.\n", sizeText(l.limit)))
		events.emit(stepLogFull, l.at, fmt.Sprintf("%s reached the limit of %s for the output of one attempt, so the rest of it is not stored", outputName(l.at.Step, ""), sizeText(l.limit)), withSource(fields{"limit_mb": int(l.limit >> 20), "err": fmt.Sprintf("limit of %s reached", sizeText(l.limit))}, l.source))
		if !own {
			return
		}
	}
	if l.cut {
		text = cutText(line, stepLogNoteChars) + "\n"
	}
	for text != "" {
		end := strings.IndexByte(text, '\n') + 1
		l.put(text[:end])
		text = text[end:]
	}
}

// put writes a line and its time.
func (l *stepLog) put(text string) {
	start := l.offset
	n, err := io.WriteString(l.out, text)
	l.offset += int64(n)
	l.added += int64(n)
	if err != nil {
		l.lost++
		l.failure = firstError(l.failure, err)
		return
	}
	l.last = max(l.last, l.now().UnixMilli())
	if l.times == nil {
		l.lostTimes++
		return
	}
	if _, err = fmt.Fprintf(l.times, "%d %d\n", start, l.last); err != nil {
		l.lostTimes++
		l.failure = firstError(l.failure, err)
	}
}

// close ends the attempt. Lines that could not be written give one step.log_failed.
func (l *stepLog) close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var closeErr error
	for _, f := range l.files {
		closeErr = firstError(closeErr, f.Close())
	}
	file, lost := l.path, l.lost
	if lost == 0 && l.lostTimes > 0 {
		file, lost = timesPath(l.path), l.lostTimes
	}
	if lost > 0 || closeErr != nil {
		events.emit(stepLogFailed, l.at, fmt.Sprintf("%d lines of %s could not be written, so its session is incomplete", lost, outputName(l.at.Step, "")), withSource(fields{"file": file, "lost_lines": lost, "err": firstError(l.failure, closeErr)}, l.source))
	}
	return closeErr
}

func firstError(first, next error) error {
	if first != nil {
		return first
	}
	return next
}

// sizeText is a limit in MB, or in bytes below one MB.
func sizeText(limit int64) string {
	if limit%(1<<20) == 0 {
		return fmt.Sprintf("%d MB", limit>>20)
	}
	return fmt.Sprintf("%d bytes", limit)
}

// stepOutput is the step log and the times of one step.
type stepOutput struct {
	run, step string
	paths     []string // the step log first
}

// outputRemoval is what one round of removing step logs did.
type outputRemoval struct {
	files  int
	bytes  int64
	failed []string
	first  error
	gone   []stepOutput // steps whose step log went
}

// removeStepLogs removes the step logs and times of runs that finished more
// than logs.step_keep_days ago, but not while a report of the step waits or is
// being made. Answers, reports and the state stay; run.json says when and why.
// The files are removed outside the engine's lock.
func (e *engine) removeStepLogs(now time.Time) {
	due, days := e.oldStepLogs(now)
	if len(due) == 0 {
		return
	}
	round := removeOutputs(due)
	e.markRemoved(round.gone, days, now)
	if round.files > 0 {
		events.emit(logRemoved, where{}, fmt.Sprintf("The output of %d old steps was removed, %d files after %d days", len(round.gone), round.files, days), fields{"kind": "sessions", "files": round.files, "bytes": round.bytes, "because": "age"})
	}
	if len(round.failed) > 0 {
		events.emit(logRemoveFailed, where{}, fmt.Sprintf("%d files of old step output could not be removed", len(round.failed)), fields{"kind": "sessions", "files": len(round.failed), "paths": round.failed[:min(5, len(round.failed))], "err": round.first})
	}
}

// oldStepLogs are the outputs that are due for removal, and the setting.
func (e *engine) oldStepLogs(now time.Time) ([]stepOutput, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	days := e.s.integer("logs", "step_keep_days")
	if days == 0 {
		return nil, 0
	}
	limit := now.AddDate(0, 0, -days)
	reports := e.s.str("report", "url") != ""
	var due []stepOutput
	for _, r := range e.runs {
		if r.Finished.IsZero() || !r.Finished.Before(limit) {
			continue
		}
		for _, p := range r.Steps {
			waits := reports && (p.Report == "queued" || p.Report == "generating") || e.reports[job{r.ID, p.Name}]
			if p.Attempts == 0 || waits || p.Output != nil && p.Output.State == "removed" {
				continue
			}
			log := filepath.Join(e.s.folder("results"), r.ID, ".state", p.Name+".log")
			due = append(due, stepOutput{r.ID, p.Name, []string{log, timesPath(log)}})
		}
	}
	return due, days
}

// removeOutputs removes the files. One that is not there is normal.
func removeOutputs(due []stepOutput) outputRemoval {
	var round outputRemoval
	for _, output := range due {
		for i, path := range output.paths {
			info, err := os.Lstat(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err == nil {
				err = os.Remove(path)
			}
			if err != nil {
				round.failed = append(round.failed, path)
				round.first = firstError(round.first, err)
				continue
			}
			round.files++
			round.bytes += info.Size()
			if i == 0 {
				round.gone = append(round.gone, output)
			}
		}
	}
	return round
}

// markRemoved writes in run.json that the output of these steps was removed.
func (e *engine) markRemoved(gone []stepOutput, days int, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	changed := map[*run]bool{}
	for _, output := range gone {
		r := e.getRun(output.run)
		if r == nil || r.getStep(output.step) == nil {
			continue
		}
		r.getStep(output.step).Output = &outputState{State: "removed", At: now.UTC(), KeepDays: days}
		changed[r] = true
	}
	for r := range changed {
		e.persist(r)
	}
}
