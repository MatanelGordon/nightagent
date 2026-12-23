package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"
)

// A run as ZIP (specification F9): its records, the full step logs with their
// times, its state and its answers, every known secret hidden, and README.txt,
// which says what is missing or was cut. Files are opened without following
// links and only when they are regular files.

const logDownloadAnswerMax = 64 << 20 // an answer above this is left out

// logDownloadStep is what the ZIP takes from a step, under the engine's lock.
type logDownloadStep struct {
	name, status string
	attempts     int
	output       *outputState
}

// logDownloadZip writes the files of one run into a ZIP.
type logDownloadZip struct {
	ctx     context.Context
	z       *zip.Writer
	id      string
	results string
	zone    *time.Location
	missing []string             // lines of README.txt
	ids     []logDownloadSession // of every step, for sessions.jsonl
}

// logDownloadSession is a line of sessions.jsonl: the harness session of one
// attempt of a step, or of the part of it after a lost session.
type logDownloadSession struct {
	Step     string `json:"step"`
	Attempt  int    `json:"attempt"`
	Resuming bool   `json:"resuming"`
	Session  string `json:"session,omitempty"`
}

// logDownloadRun sends the ZIP of one run.
func (e *engine) logDownloadRun(w http.ResponseWriter, r *http.Request, id string) {
	e.mu.Lock()
	known := e.getRun(id)
	var started time.Time
	var steps []logDownloadStep
	if known != nil {
		started = known.Started
		for _, p := range known.Steps {
			step := logDownloadStep{name: p.Name, status: p.Status, attempts: p.Attempts}
			if p.Output != nil {
				output := *p.Output
				step.output = &output
			}
			steps = append(steps, step)
		}
		id = known.ID
	}
	results, logs, zone := e.s.folder("results"), e.s.folder("logs"), e.s.zone
	e.mu.Unlock()
	if known == nil {
		logsFailed(w, r, logsMistake("run %q is not a run of this NightAgent", id))
		return
	}
	out := logDownloadOpen(w, "application/zip", "nightagent-"+id+".zip")
	job := &logDownloadZip{ctx: r.Context(), z: zip.NewWriter(out.buf), id: id, results: results, zone: zone}
	err := job.records(logs, started)
	if err == nil {
		err = job.state()
	}
	for _, step := range steps {
		if !safeName(step.name) {
			job.missing = append(job.missing, fmt.Sprintf("%q: its name is not a safe file name, so its files were left out", step.name))
			continue
		}
		if err == nil {
			err = job.session(step)
		}
		if err == nil {
			err = job.answer(step)
		}
	}
	if err == nil {
		err = job.sessions()
	}
	if err == nil {
		err = job.readme()
	}
	if err == nil {
		err = job.z.Close()
	}
	out.finish(r, err)
}

// create starts a file of the ZIP, once the client is still there.
func (j *logDownloadZip) create(name string) (io.Writer, error) {
	if err := j.ctx.Err(); err != nil {
		return nil, err
	}
	return j.z.CreateHeader(&zip.FileHeader{Name: j.id + "/" + name, Method: zip.Deflate, Modified: time.Now()})
}

// records are the records of the run, from the hour before it began.
func (j *logDownloadZip) records(folder string, started time.Time) error {
	stats := &logReadStats{}
	app, err := logReadAppOpen(folder, logQuery{From: started.Add(-time.Hour)}, nil, stats)
	if err != nil {
		return err
	}
	out, err := j.create("records.jsonl")
	if err != nil {
		return err
	}
	marker := []byte(`"run":` + recordJSON(j.id))
	for _, entry := range app.files {
		if err := j.recordsOf(entry, marker, out, stats); err != nil {
			return err
		}
	}
	if stats.damaged > 0 {
		j.missing = append(j.missing, fmt.Sprintf("records.jsonl: %d damaged lines of the log were left out", stats.damaged))
	}
	if note := stats.text(); note != "" {
		j.missing = append(j.missing, "records.jsonl: "+note)
	}
	return nil
}

func (j *logDownloadZip) recordsOf(entry logEntry, marker []byte, out io.Writer, stats *logReadStats) error {
	f, err := logReadOpen(entry.path)
	switch {
	case logReadMissing(err):
		stats.note = logReadNoteRemoved
		return nil
	case logReadLocked(err):
		stats.logs++
		return nil
	case err != nil:
		return err
	}
	defer f.Close()
	hide, names := events.scrubber(), logReadNames()
	lines := logReadLinesOf(f, 0, f.size(), logReadMaxRecord)
	for {
		line, _, long, err := lines.next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if long || !bytes.Contains(line, marker) {
			continue
		}
		if r, ok := logReadRecordOf(line); !ok {
			stats.damaged++
			continue
		} else if r.Run != j.id {
			continue
		}
		if _, err := io.WriteString(out, logRawHideRecord(line, hide, names)+"\n"); err != nil {
			return err
		}
	}
}

// state is run.json, as it is now.
func (j *logDownloadZip) state() error {
	text, why, err := logDownloadRead(filepath.Join(j.results, j.id, ".state", "run.json"))
	if err != nil {
		return err
	}
	if text == nil {
		j.missing = append(j.missing, "run.json: "+why)
		return nil
	}
	hidden, ok := logRawHideJSON(text, events.scrubber())
	var pretty bytes.Buffer
	if !ok || json.Indent(&pretty, []byte(hidden), "", "  ") != nil {
		pretty.Reset()
		pretty.WriteString(events.scrubber().text(string(text)))
	}
	out, err := j.create("run.json")
	if err == nil {
		_, err = out.Write(append(pretty.Bytes(), '\n'))
	}
	return err
}

// logDownloadRead reads a small file whole, or says why it did not.
func logDownloadRead(path string) ([]byte, string, error) {
	f, err := logReadOpen(path)
	switch {
	case errors.Is(err, errLogGone):
		return nil, "not a regular file, so it was not read", nil
	case logReadMissing(err):
		return nil, "missing", nil
	case logReadLocked(err):
		return nil, "not readable: permission denied", nil
	case err != nil:
		return nil, "", err
	}
	defer f.Close()
	if f.size() > logDownloadAnswerMax {
		return nil, fmt.Sprintf("left out, it has more than %d MB", logDownloadAnswerMax>>20), nil
	}
	b := make([]byte, f.size())
	if _, err = f.ReadAt(b, 0); err != nil && !errors.Is(err, io.EOF) {
		return nil, "", err
	}
	return b, "", nil
}

// session is the step log of a step with its times, or a line in README.txt.
func (j *logDownloadZip) session(step logDownloadStep) error {
	if output := step.output; output != nil && output.State == "removed" {
		j.missing = append(j.missing, fmt.Sprintf("%s: its session was removed after %d days, on %s", step.name, output.KeepDays, output.At.In(j.zone).Format("2006-01-02 15:04")))
		return nil
	}
	path := logReadStepLog(j.results, where{Run: j.id, Step: step.name})
	f, err := logReadOpen(path)
	switch {
	case errors.Is(err, errLogGone):
		j.missing = append(j.missing, step.name+": its session is not a regular file, so it was not read")
		return nil
	case logReadMissing(err) && step.attempts > 0:
		j.missing = append(j.missing, step.name+": its session is missing")
		return nil
	case logReadMissing(err):
		return nil
	case logReadLocked(err):
		j.missing = append(j.missing, step.name+": its session could not be read: permission denied")
		return nil
	case err != nil:
		return err
	}
	defer f.Close()
	if output := step.output; output != nil && output.State == "cut" {
		j.missing = append(j.missing, fmt.Sprintf("%s: its session was cut at the limit of %d MB of one attempt, on %s", step.name, output.LimitMB, output.At.In(j.zone).Format("2006-01-02 15:04")))
	}
	out, err := j.create("sessions/" + step.name + ".log")
	if err != nil {
		return err
	}
	if err := j.hideLines(f, out, step.name); err != nil {
		return err
	}
	if err := j.keepIDs(path, f, step.name); err != nil {
		return err
	}
	times, why, err := logDownloadRead(timesPath(path))
	if err != nil {
		return err
	}
	if times == nil {
		j.missing = append(j.missing, step.name+": the times of its session are "+why)
		return nil
	}
	if out, err = j.create("sessions/" + step.name + ".times"); err == nil {
		_, err = out.Write(times)
	}
	return err
}

// keepIDs notes the sessions of a step log for sessions.jsonl, with their
// secrets hidden as in the copy of the log.
func (j *logDownloadZip) keepIDs(path string, f *logReadFile, name string) error {
	pieces, err := logIDsOf(path, f).all(f)
	if err != nil {
		return err
	}
	hide := events.scrubber()
	for _, piece := range pieces {
		if piece.Attempt > 0 {
			j.ids = append(j.ids, logDownloadSession{Step: name, Attempt: piece.Attempt, Resuming: piece.Resuming, Session: hide.fresh().text(piece.ID)})
		}
	}
	return nil
}

// sessions is sessions.jsonl, which says which harness session each attempt
// of each step ran in. The rows of the step logs name them too (logRow.Session).
func (j *logDownloadZip) sessions() error {
	out, err := j.create("sessions.jsonl")
	if err != nil {
		return err
	}
	for _, entry := range j.ids {
		b, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		if _, err := out.Write(append(b, '\n')); err != nil {
			return err
		}
	}
	return nil
}

// hideLines copies a step log line by line with its secrets hidden: a line of
// JSON keeps its shape, and its texts, like the other lines, go through the
// scrubber of the file, which remembers a private key over several lines.
func (j *logDownloadZip) hideLines(f *logReadFile, out io.Writer, name string) error {
	hide := events.scrubber()
	lines := logReadLinesOf(f, 0, f.size(), logReadMaxLine)
	skipped := 0
	for {
		line, _, long, err := lines.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if err := j.ctx.Err(); err != nil {
			return err
		}
		text := "[NightAgent] a line longer than 32 MB was left out"
		_, isJSON := logDigestRead(line)
		switch {
		case long:
			skipped++
		case isJSON:
			text = logRawHideKeyed(line, hide) // a key that its texts begin goes on in the lines after it
		default:
			text = hide.line(string(line))
		}
		if _, err := io.WriteString(out, text+"\n"); err != nil {
			return err
		}
	}
	if skipped > 0 {
		j.missing = append(j.missing, fmt.Sprintf("%s: %d lines longer than 32 MB were left out of its session", name, skipped))
	}
	return nil
}

// answer is the answer of a step, with its secrets hidden. A step that did
// not end well may have none.
func (j *logDownloadZip) answer(step logDownloadStep) error {
	name := outputName(step.name, ".md")
	text, why, err := logDownloadRead(filepath.Join(j.results, j.id, name))
	if err != nil {
		return err
	}
	if text == nil {
		if step.status == "done" || why != "missing" {
			j.missing = append(j.missing, step.name+": its answer is "+why)
		}
		return nil
	}
	out, err := j.create("answers/" + name)
	if err == nil {
		_, err = io.WriteString(out, events.scrubber().text(string(text)))
	}
	return err
}

// readme says what the ZIP holds, and what is missing or was cut.
func (j *logDownloadZip) readme() error {
	var b strings.Builder
	fmt.Fprintf(&b, "NightAgent run %s, downloaded %s (%s).\n\n", j.id, time.Now().In(j.zone).Format("2006-01-02 15:04"), j.zone)
	b.WriteString("records.jsonl  NightAgent's own records about this run\n")
	b.WriteString("run.json       the state of the run and its steps\n")
	b.WriteString("sessions.jsonl  the harness session of each attempt of each step, two for an attempt that lost its saved session\n")
	b.WriteString("sessions/      what the harness of each step printed, and the time of each line (.times)\n")
	b.WriteString("answers/       the answer of each step\n\n")
	b.WriteString("Secrets that NightAgent knows are replaced by [hidden], also in the answers. This is a safety net:\na secret in a form that nobody recognises is not hidden.\n\n")
	if len(j.missing) == 0 {
		b.WriteString("Nothing is missing or cut.\n")
	} else {
		b.WriteString("Missing or cut:\n")
		for _, line := range j.missing {
			b.WriteString("- " + line + "\n")
		}
	}
	out, err := j.create("README.txt")
	if err == nil {
		_, err = io.WriteString(out, b.String())
	}
	return err
}
