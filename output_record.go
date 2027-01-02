package main

import (
	"fmt"
	"path/filepath"
	"strings"
)

// What run.json says of the folder for the new files of a step.

// toldOutput is the output folder that a session was told, by the note or in
// place of {output_dir}. Dir is "" when a prompt with {output_dir} had none.
type toldOutput struct {
	Dir string `json:"dir"`
	// Inside says that the setting was a relative path, so that the folder has
	// to stay inside the folder of the configuration file.
	Inside bool `json:"inside,omitempty"`
	// Machine is where the folder is when the harness ran on another machine.
	Machine string `json:"machine,omitempty"`
}

// newToldOutput is what a new session of a prompt is told, or nil for nothing.
func newToldOutput(s *settings, p prompt) *toldOutput {
	folder := promptFolder(s, p)
	if folder.dir == "" && (p.Options.hasProject() || p.Options.Workdir != "" || !strings.Contains(p.Body, "{output_dir}")) {
		return nil
	}
	told := &toldOutput{Dir: folder.dir, Inside: folder.inside}
	if told.Dir != "" {
		told.Machine = outputMachine(s)
	}
	return told
}

// toldOutputDir is what the saved session of the step was told. A step of an
// earlier release has only the folder of the note: when that is the folder of
// the setting, the setting says whether it has to stay inside.
func (p *step) toldOutputDir(s *settings) *toldOutput {
	if p.Told == nil && p.OutputDir != "" {
		return &toldOutput{Dir: p.OutputDir, Inside: p.OutputDir == outputDir(s) && outputDirInside(s)}
	}
	return p.Told
}

// outputRecord is what a step says of its output folder in run.json. The parts
// belong together, so they are saved and put back together.
type outputRecord struct {
	dir, id string
	told    *toldOutput
}

func (p *step) outputRecord() outputRecord {
	return outputRecord{dir: p.OutputDir, id: p.OutputID, told: p.Told}
}

func (p *step) setOutput(r outputRecord) { p.OutputDir, p.OutputID, p.Told = r.dir, r.id, r.told }

func (r outputRecord) same(other outputRecord) bool {
	told := r.told == other.told || r.told != nil && other.told != nil && *r.told == *other.told
	return told && r.dir == other.dir && r.id == other.id
}

// newOutputRecord is the record of a new session of a prompt. Its folder is
// empty beside a project, for a workdir without an output_dir, and without a
// setting.
func newOutputRecord(s *settings, p prompt) outputRecord {
	folder := promptFolder(s, p)
	record := outputRecord{dir: folder.dir, told: newToldOutput(s, p)}
	if folder.step {
		record.id = filepath.Base(folder.dir)
	}
	return record
}

// recordOutputDir keeps on the step the folder its new session is told, for the
// check of a session that goes on, for later sessions when the folder is that of
// the step alone, and for the line in the answer and the report. A state that
// cannot be saved is an error: the harness is not started.
func (e *engine) recordOutputDir(s *settings, j job, input prompt, in attemptInput) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(j.run)
	if r == nil || r.getStep(j.step) == nil {
		return nil
	}
	p := r.getStep(j.step)
	before, now := p.outputRecord(), newOutputRecord(s, input)
	if before.same(now) {
		return nil
	}
	p.setOutput(now)
	if err := e.persist(r); err != nil {
		p.setOutput(before)
		in.cancel(errStateNotSaved)
		return fmt.Errorf("save the output folder of the step: %w", err)
	}
	return nil
}
