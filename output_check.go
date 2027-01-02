package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The looks at harness.output_dir: when the settings are loaded or saved, when
// the Settings page asks, and before each session. The rules are in
// output_note.go. Every look is bounded, because a network share that died can
// block a file operation for good.

// outputUnchecked is a problem of harness.output_dir that a repair of the disk
// ends without a change of the settings: a link that cannot be followed, or a
// file system that does not answer. It warns at the start and stops no start;
// until it is repaired a new session that is told the folder fails, and one that
// goes on waits for a disk that does not answer (runner_folder_wait.go).
type outputUnchecked struct{ text string }

func (p *outputUnchecked) Error() string { return p.text }

// outputCheckPause is the wait between two questions to a folder that did not
// answer. Tests shorten it.
var outputCheckPause = 100 * time.Millisecond

// lookAtOutputDir looks at dir once by the rules, no longer than ctx: problem
// is what the look found, and err that there was no answer. The look can go on
// after that, so it reads a copy of s and writes only a variable of its own.
func lookAtOutputDir(ctx context.Context, s *settings, dir string, rules func(*settings) error) (problem, err error) {
	own := &settings{file: s.file, values: cloneConfig(s.values)}
	var found error
	if err := folderChecks.answer(ctx, outputCheckKey(s, dir), func() error { found = rules(own); return nil }); err != nil {
		return nil, err
	}
	return found, nil
}

// outputCheckKey names the look at dir in folderChecks. The folders that dir is
// compared with are part of it: a look that hangs on one of them must not
// refuse the save that names another.
func outputCheckKey(s *settings, dir string) string {
	parts := []string{"output " + dir}
	for _, name := range outputRuleSettings() {
		section, key, _ := strings.Cut(name, ".")
		value, _ := s.values[section][key].(string)
		parts = append(parts, value)
	}
	return strings.Join(parts, "\n")
}

// outputRuleSettings are the settings that decide whether harness.output_dir is
// allowed.
func outputRuleSettings() []string {
	names := append([]string{"harness.output_dir"}, templateSettings...)
	for _, key := range checkedFolders {
		names = append(names, "folders."+key)
	}
	return names
}

// loadedOutputDir is the check of (*settings).validate. problem is what a
// repair of the disk ends, and err what can never be right. It looks once: a
// save holds the lock of the engine.
func loadedOutputDir(s *settings) (problem, err error) {
	value, _ := s.values["harness"]["output_dir"].(string)
	if value == "" {
		return nil, nil
	}
	if err := outputDirValue(outputDirKey, value); err != nil {
		return nil, err
	}
	found := boundedOutputDir(context.Background(), s, validateOutputDir)
	var unchecked *outputUnchecked
	if errors.As(found, &unchecked) {
		return found, nil
	}
	return nil, found
}

// outputDirNow is what is wrong with harness.output_dir at this moment.
func outputDirNow(ctx context.Context, s *settings) error {
	if outputDir(s) == "" {
		return nil
	}
	return boundedOutputDir(ctx, s, func(own *settings) error {
		return outputPlace{dir: outputDir(own), inside: outputDirInside(own)}.refusal(own)
	})
}

// boundedOutputDir is one look at harness.output_dir of at most
// folderCheckTime. No answer is a problem too.
func boundedOutputDir(ctx context.Context, s *settings, rules func(*settings) error) error {
	ctx, cancel := context.WithTimeout(ctx, folderCheckTime)
	defer cancel()
	found, err := lookAtOutputDir(ctx, s, outputDir(s), rules)
	if err != nil { // also when too many looks at folders wait already
		return &outputUnchecked{fmt.Sprintf("harness.output_dir did not answer within %s: check that the disk or the network share is there", folderCheckTime)}
	}
	return found
}

// outputSaveRefusal refuses settings that bring a problem of the output folder:
// another output folder that cannot be checked, or a change of what it is
// compared with that makes a problem which was not known before. A problem that
// was there already refuses no other save, or a service that started with it
// could not even move its History folder.
func outputSaveRefusal(before, after *settings) error {
	problem, known := after.outputProblem, before.outputProblem
	switch {
	case problem == nil || !outputRulesDiffer(before, after):
		return nil
	case outputDir(before) == outputDir(after) && known != nil && known.Error() == problem.Error():
		return nil
	}
	return problem
}

// outputRulesDiffer says whether a and b decide differently about the output folder.
func outputRulesDiffer(a, b *settings) bool {
	return slices.ContainsFunc(outputRuleSettings(), func(name string) bool {
		section, key, _ := strings.Cut(name, ".")
		return a.values[section][key] != b.values[section][key]
	})
}

// outputProblemsNow looks at the output folder of the saved settings, and by
// those in use when they decide differently until a restart. No lock is held.
func (e *engine) outputProblemsNow(ctx context.Context) (saved, inUse error) {
	e.mu.Lock()
	pending, running := e.pending, e.s
	e.mu.Unlock()
	saved = outputDirNow(ctx, pending)
	if outputRulesDiffer(pending, running) {
		inUse = outputDirNow(ctx, running)
	}
	return saved, inUse
}

// settingsWarning is one problem of the saved settings that the Settings page
// shows at the setting.
type settingsWarning struct {
	Setting string `json:"setting"`
	Text    string `json:"text"`
}

// outputWarnings has the problem of the saved settings, or else the one of the
// settings in use: prompts are checked with those until the restart.
func outputWarnings(saved, inUse error) []settingsWarning {
	switch {
	case saved != nil:
		return []settingsWarning{{Setting: "harness.output_dir", Text: saved.Error()}}
	case inUse != nil:
		return []settingsWarning{{Setting: "harness.output_dir", Text: inUse.Error() + ". This holds until NightAgent is restarted: the saved settings are fine"}}
	}
	return []settingsWarning{}
}

// outputPlace is the output folder of one attempt: dir, or "" for none.
type outputPlace struct {
	dir string
	// base is the folder that dir lies in when dir is that of a step alone, or "".
	base string
	// inside says that dir has to stay inside the folder of the configuration file.
	inside bool
	// resumed says that a session goes on with the folder.
	resumed bool
	// pinned says that Retry uses dir again, whatever the setting says then.
	pinned bool
	// earlier says that dir is from another harness.output_dir than the one of now.
	earlier bool
	// fromPrompt says that the prompt names dir itself, in its output_dir.
	fromPrompt bool
}

// top is the folder that the settings or the prompt name. The looks at dir have
// its key in folderChecks: with one key for each step a dead share would use up
// all of them in one night.
func (p outputPlace) top() string {
	if p.base != "" {
		return p.base
	}
	return p.dir
}

// key is how messages name the setting or the key that gave the folder.
func (p outputPlace) key() string {
	switch {
	case p.fromPrompt:
		return "output_dir of the prompt"
	case p.base != "" && p.earlier: // the setting names another folder now
		return "the folder of this step"
	}
	return outputDirKey
}

// attemptOutputPlace is the folder that an attempt may be writing new files to.
// A new session is told the folder of promptFolder. The output_dir of a prompt
// and the folder of a step alone stay the same for all sessions. Any other session
// that goes on has the folder it was told, whatever the setting says now. Only a
// step that an earlier release started can lack it: then the setting stands for
// it when the prompt names {output_dir}.
func attemptOutputPlace(s *settings, p prompt, session string, told *toldOutput) outputPlace {
	folder := promptFolder(s, p)
	place := outputPlace{dir: folder.dir, inside: folder.inside, fromPrompt: folder.named(), resumed: session != ""}
	if folder.step {
		place.base = filepath.Dir(folder.dir)
		place.earlier = place.base != outputDir(s)
		return place
	}
	switch {
	case session == "" || folder.own || told == nil && strings.Contains(p.Body, "{output_dir}"):
		return place
	case told == nil:
		return outputPlace{resumed: true}
	}
	return outputPlace{dir: told.Dir, inside: told.Inside, resumed: true, earlier: told.Dir != outputDir(s)}
}

// refusal is why new files may not go to the folder. It says where the folder
// leads when that is not its path: the owner sees that it is a link. The folder
// that the one of a step lies in has to follow the rules too.
func (p outputPlace) refusal(s *settings) error {
	err := outputFolderRules(s, p.key(), p.top(), p.inside)
	if err == nil && p.base != "" {
		err = outputFolderRules(s, p.key(), p.dir, p.inside)
	}
	if err == nil {
		return nil
	}
	leads := ""
	if real := resolvedPath(p.dir); real != p.dir {
		leads = ", which now leads to " + real
	}
	switch {
	case p.earlier && p.resumed:
		return fmt.Errorf("%w (the session was told %s%s)", err, p.dir, leads)
	case p.base != "" && (p.earlier || leads != ""):
		return fmt.Errorf("%w (the folder of this step is %s%s)", err, p.dir, leads)
	case leads != "":
		return fmt.Errorf("%w (%s is %s%s)", err, p.key(), p.dir, leads)
	}
	return err
}

// named is how a reason names the folder.
func (p outputPlace) named() string {
	if p.earlier {
		return p.dir + ", from an earlier harness.output_dir"
	}
	return p.key()
}

// stopped is what a folder that cannot be used means for its attempt.
func (p outputPlace) stopped() string {
	if p.resumed {
		return "the session was not continued"
	}
	return "the prompt was not started"
}

// refused is the reason of an attempt whose folder is refused.
func (p outputPlace) refused(refusal error) error {
	allowed := "no longer allowed"
	if p.fromPrompt && !p.resumed { // nobody looked at this folder before
		allowed = "not allowed"
	}
	return fmt.Errorf("%s, because its output folder is %s: %w%s", p.stopped(), allowed, refusal, p.wayOut())
}

// wayOut ends a reason with what helps when Retry does not.
func (p outputPlace) wayOut() string {
	if p.pinned {
		return pinnedWayOut
	}
	return ""
}

// silence says that the folder gave no answer to patientOutputLook.
func (p outputPlace) silence() string {
	return fmt.Sprintf("(%s) did not answer within %s, nor within %[2]s more: check that the disk or the network share is there", p.named(), folderCheckTime)
}

// outputSilent is the error of checkedOutputDir for a folder that did not
// answer. A session that goes on waits for such a folder (runner_folder_wait.go).
type outputSilent struct{ text string }

func (o *outputSilent) Error() string { return o.text }

// checkedOutputDir checks the folder of an attempt against the file system as it
// is now: a link made or pointed elsewhere after the settings were loaded is
// seen here. It reads the disk, so it runs outside the lock of the engine. A
// folder that does not answer within folderCheckTime is asked again for as long
// once more, because a disk that sleeps needs a moment; an answer is final.
func checkedOutputDir(ctx context.Context, s *settings, place outputPlace) error {
	if place.dir == "" {
		return nil
	}
	refusal, err := patientOutputLook(ctx, s, place, place.refusal)
	switch {
	case ctx.Err() != nil: // canceled, or NightAgent stops
		return ctx.Err()
	case err != nil:
		return &outputSilent{place.stopped() + ", because its output folder " + place.silence() + place.wayOut()}
	case refusal != nil:
		return place.refused(refusal)
	}
	return nil
}

// patientOutputLook asks rules about the folder until there is an answer, twice
// folderCheckTime has passed or ctx ends. One look waits for folderCheckTime.
// While an overdue one still runs, folderChecks refuses the next at once, so
// the pause keeps the questions apart.
func patientOutputLook(ctx context.Context, s *settings, place outputPlace, rules func(*settings) error) (found, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*folderCheckTime)
	defer cancel()
	for {
		once, done := context.WithTimeout(ctx, folderCheckTime)
		found, err = lookAtOutputDir(once, s, place.top(), rules)
		done()
		if err == nil {
			return found, nil
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(outputCheckPause):
		}
	}
}
