package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

// The folder of one step alone, <harness.output_dir>/<id>, and what the harness
// is told of the folder for new files. The rules for folders are in
// output_note.go, and the looks at them in output_check.go.

// outputIDPattern is the form of an ID: 80 random bits, and no character that
// means something in a path. No name of a prompt, a chain or a run is part of it.
var outputIDPattern = regexp.MustCompile(`^[a-z2-7]{16}$`)

func newOutputID() string { return strings.ToLower(rand.Text()[:16]) }

// stepFolder is the folder of a step alone, as launch gives it to an attempt.
// The zero value is that of a step whose new files go to a shared folder.
type stepFolder struct {
	id string
	// pinned says that run.json has the folder already, as told. Without it a new
	// session makes one of harness.output_dir and id.
	pinned bool
	told   *toldOutput
}

// stepFolder is the folder that run.json pins for the step, or else a new ID
// when the settings give each step a folder. The caller holds e.mu.
func (p *step) stepFolder(s *settings) stepFolder {
	if p.OutputID != "" {
		return stepFolder{id: p.OutputID, pinned: true, told: p.Told}
	}
	if each, _ := s.values["harness"]["output_per_step"].(bool); !each || outputDir(s) == "" {
		return stepFolder{}
	}
	return stepFolder{id: newOutputID()}
}

// errForeignFolder never names what stands in run.json, because that can be
// anything.
var errForeignFolder = errors.New("the folder of this step in run.json is not one that NightAgent made")

// pinnedWayOut ends the reason of an attempt that could not use the folder that
// its step has for good.
const pinnedWayOut = ". Retry keeps this folder. Run again takes the folder from the settings as they are now"

// check says whether NightAgent can have made told for the ID. It does not look
// at the disk.
func (f stepFolder) check() error {
	if !outputIDPattern.MatchString(f.id) || f.told == nil || !filepath.IsAbs(f.told.Dir) ||
		filepath.Base(f.told.Dir) != f.id || filepath.Clean(f.told.Dir) != f.told.Dir || outputDirValue("", f.told.Dir) != nil {
		return errForeignFolder
	}
	return nil
}

// at is the folder of the step for an attempt with this session, or nil when it
// uses a shared one. A session that goes on and was told a shared folder keeps
// that. So does a step whose own folder would have a path that check refuses.
func (f stepFolder) at(s *settings, session string) (*toldOutput, error) {
	switch {
	case f.pinned:
		return f.told, f.check()
	case f.id == "" || session != "" || outputDir(s) == "":
		return nil, nil
	}
	f.told = &toldOutput{Dir: filepath.Join(outputDir(s), f.id), Inside: outputDirInside(s)}
	if f.check() != nil {
		return nil, nil
	}
	return f.told, nil
}

// promptOutput is what an attempt found out about the folder for the new files
// of its prompt.
type promptOutput struct {
	// step is the folder of the step alone, or nil.
	step *toldOutput
	// dir is the folder that the session has, or "" for none.
	dir string
	// pass is the folder that harness.dir_args passes, or "" for none.
	pass string
}

// attemptOutput finds the folder of an attempt and checks it. A session that
// goes on waits for a folder that does not answer. No error is worth a retry:
// a person has to look at the folder first. The step keeps its session then.
func (e *engine) attemptOutput(ctx context.Context, s *settings, j job, p prompt, in attemptInput) (promptOutput, error) {
	folder, err := in.folder.at(s, in.session)
	if err != nil {
		return promptOutput{}, fmt.Errorf("%s, because %w%s", outputPlace{resumed: in.session != ""}.stopped(), err, pinnedWayOut)
	}
	p.Output = promptOutput{step: folder}
	place := attemptOutputPlace(s, p, in.session, in.told)
	place.pinned = in.folder.pinned
	err = checkedOutputDir(ctx, s, place)
	var silent *outputSilent
	if place.resumed && errors.As(err, &silent) {
		err = e.waitForFolder(ctx, s, j, in, place)
	}
	if err != nil {
		return promptOutput{}, err
	}
	p.Output.dir, p.Output.pass = place.dir, passedOutputDir(ctx, s, place)
	return p.Output, nil
}

// statOutputDir looks at the folder for harness.dir_args. Tests replace it.
var statOutputDir = os.Stat

// passedOutputDir is the folder that harness.dir_args passes, so that a harness
// which is limited to some folders may write new files: the one that the folder
// of a step lies in, because NightAgent does not make the folder itself. "" when
// it is not there, does not answer or is on another machine.
func passedOutputDir(ctx context.Context, s *settings, place outputPlace) string {
	if place.dir == "" || len(s.list("harness", "dir_args")) == 0 || throughSSH(s) {
		return ""
	}
	folder, stat := place.top(), statOutputDir
	problem, err := patientOutputLook(ctx, s, place, func(*settings) error {
		info, err := stat(folder)
		if err == nil && !info.IsDir() {
			err = &fs.PathError{Op: "stat", Path: folder, Err: syscall.ENOTDIR}
		}
		return err
	})
	if problem != nil || err != nil {
		return ""
	}
	return folder
}

// startedOutputDir is the folder of an attempt for step.started, as far as it
// is known without a look at the disk, or "". The caller holds e.mu.
func (p *step) startedOutputDir(s *settings, folder stepFolder, session string) string {
	switch {
	case folder.pinned && folder.check() != nil:
		return ""
	case folder.pinned:
		return folder.told.Dir
	case session != "":
		if told := p.toldOutputDir(s); told != nil {
			return told.Dir
		}
		return ""
	case !p.optionsOfText:
		return ""
	}
	own, err := folder.at(s, session)
	if err != nil {
		return ""
	}
	return promptFolder(s, prompt{Options: p.ProjectChoice.in(p.Options), Output: promptOutput{step: own}}).dir
}
