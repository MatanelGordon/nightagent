package main

import (
	"context"
	"errors"
	"time"
)

// Reading the log for the Logs page: NightAgent's own records and the rows of
// step sessions for one range, in time order (specification, sections 7 and 11).
// logsapi.go has checked every parameter before these are called, and none of
// them holds the engine lock while it reads files. These are the signatures of
// the plan with the simplest bodies: an empty range. page-reader fills them.

// logQuery is a range and its sources.
type logQuery struct {
	From, To time.Time // from is included, to is not; a zero To leaves the end open (Follow)
	App      bool      // NightAgent's own records
	Steps    []where   // the sessions of single steps, by Run and Step
	AllSteps bool      // every session in the range
	After    []logRef  // a source with one goes on behind that row, the others start at From
	MaxRows  int       // at most this many rows; 0 is no limit (a download)
	MaxBytes int64     // at most this much text of the original lines; 0 is no limit
	Run      string    // a download: this run as ZIP
	Format   string    // a download of the range: jsonl or text
}

// logRow is one line of a range. The first has only State, the others are rows:
// a record or the short form of a session line. Empty keys are left out, and
// Exact is set only to false.
type logRow struct {
	State    *logRangeState `json:"state,omitempty"`
	Ref      string    `json:"ref,omitempty"`
	TS       int64     `json:"ts,omitempty"` // Unix milliseconds
	Level    string    `json:"level,omitempty"`
	Event    string    `json:"event,omitempty"`
	Run      string    `json:"run,omitempty"`
	Step     string    `json:"step,omitempty"`
	Schedule string    `json:"schedule,omitempty"`
	Message  string    `json:"message,omitempty"`
	Src      string    `json:"src,omitempty"`
	Repeats  int       `json:"repeats,omitempty"`
	Data     fields    `json:"data,omitempty"`
	Exact    *bool     `json:"exact,omitempty"` // false: the time is estimated
	Bytes    int64     `json:"bytes,omitempty"` // the size of the original line
}

// logRangeState holds the runs that overlap the range and their steps, as they are
// now: the tables runs and steps of section 8.
type logRangeState struct {
	Runs  []logRunState  `json:"runs"`
	Steps []logStepState `json:"steps"`
}

type logRunState struct {
	Run      string `json:"run"`
	Schedule string `json:"schedule,omitempty"`
	Started  int64  `json:"started,omitempty"` // Unix milliseconds
	Finished int64  `json:"finished,omitempty"`
	Paused   int    `json:"paused,omitempty"` // 1 while the run is paused
	Steps    int    `json:"steps"`
	Done     int    `json:"done"`
	Failed   int    `json:"failed"`
	Other    int    `json:"other"`
}

type logStepState struct {
	Run      string `json:"run"`
	Step     string `json:"step"`
	Chain    string `json:"chain,omitempty"`
	Status   string `json:"status"`
	Attempts int    `json:"attempts"`
	Waits    int    `json:"waits"`
	Started  int64  `json:"started,omitempty"`
	Finished int64  `json:"finished,omitempty"`
	Harness  string `json:"harness,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Report   string `json:"report,omitempty"`
	Note     string `json:"note,omitempty"`    // the text of the step's last state
	Session  string `json:"session,omitempty"` // kept, cut, removed or none
}

// logEnd is the last line of a complete range.
type logEnd struct {
	End      bool     `json:"end"`
	Rows     int      `json:"rows"`
	Damaged  int      `json:"damaged"`
	Last     []string `json:"last"`                // the last ref of each source, for after
	MoreFrom string   `json:"more_from,omitempty"` // the time of the next row when a limit stopped it
	Note     string   `json:"note,omitempty"`      // such as "Log files were removed while this was loaded"
}

// logSize is what a range would be, before it is loaded.
type logSize struct {
	Bytes   int64           `json:"bytes"`
	Rows    int64           `json:"rows"` // estimated from the bytes
	Sources []logSourceSize `json:"sources"`
}

type logSourceSize struct {
	Source  string `json:"source"` // app, or <run>/<step>
	Bytes   int64  `json:"bytes"`
	Rows    int64  `json:"rows"`
	Session string `json:"session,omitempty"` // kept, cut, removed or none
}

// logText is a part of the full text of a row, or of its original line.
type logText struct {
	Text  string `json:"text"`
	Next  int    `json:"next"` // the offset of the next part, 0 at the end
	Total int    `json:"total"`
}

// errLogGone means that the file behind a ref has been removed: 404.
var errLogGone = errors.New("the file of this row has been removed")

// logSize says how many bytes and rows the range has, per source.
func (e *engine) logSize(q logQuery) (logSize, error) {
	return logSize{Sources: []logSourceSize{}}, nil
}

// logRange gives the state line, then every row of the range in time order, and
// returns the end line. It stops when each returns an error or ctx ends.
func (e *engine) logRange(ctx context.Context, q logQuery, each func(logRow) error) (logEnd, error) {
	if err := each(logRow{State: &logRangeState{Runs: []logRunState{}, Steps: []logStepState{}}}); err != nil {
		return logEnd{}, err
	}
	return logEnd{End: true, Last: []string{}}, nil
}

// logRaw gives length characters from offset of the readable text of a row
// (view text) or of its original line (view line).
func (e *engine) logRaw(ref, view string, offset, length int) (logText, error) {
	return logText{}, errLogGone
}
