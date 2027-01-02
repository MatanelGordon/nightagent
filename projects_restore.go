package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// What a user can ask for: DELETE with files trash moves the folder of a project to the
// trash (projects_trash.go), Restore brings it back, and Keep lets a temporary project
// stay.

// trashByUser answers DELETE /api/projects/{id} with files trash.
func (e *engine) trashByUser(w http.ResponseWriter, r *http.Request, id, tag string) {
	p, err := e.projectToMove(id, tag)
	switch {
	case err != nil:
	case !p.Managed || p.Machine != "" || p.Box == nil:
		err = newScheduleError(http.StatusConflict, "not_managed", "NightAgent did not make this folder on this machine, so it does not move it to the trash. Send files keep.").at("files")
	case p.State != projectActive:
		err = newScheduleError(http.StatusConflict, "not_ready", "Only an active project can go to the trash. Read the project again to see its state.")
	}
	if err != nil {
		respondError(w, r, err)
		return
	}
	still := func(now project, _ *settings) error {
		if projectTag(now) != `"`+tag+`"` {
			return projectRevisionChanged()
		}
		return r.Context().Err()
	}
	moved, holds, err := e.trashProject(p, trashWish{trashUser, e.projectHeld(p, true, projectNow), still}, projectNow)
	if err != nil || len(holds) > 0 {
		e.refuseTrash(w, r, moved, holds, err)
		return
	}
	disk, err := e.projectsNow()
	if err != nil {
		respondError(w, r, err)
		return
	}
	w.Header().Set("ETag", projectsTag(disk))
	respond(w, e.projectsView(r.Context(), disk, listedAlways))
}

// projectToMove is the project with this ID when it still has the tag.
func (e *engine) projectToMove(id, tag string) (project, error) {
	disk, err := e.projectsNow()
	if err != nil {
		return project{}, err
	}
	i := slices.IndexFunc(disk.Projects, func(p project) bool { return p.ID == id && p.State != projectStateRemoved })
	if i < 0 {
		return project{}, projectNotFound()
	}
	if projectTag(disk.Projects[i]) != `"`+tag+`"` {
		return project{}, projectRevisionChanged()
	}
	return disk.Projects[i], nil
}

// trashRefusals are the codes of the words, the most important one first. Any other
// word is not_ready.
var trashRefusals = []struct {
	word, code string
	status     int
}{
	{heldInUse, "project_in_use", http.StatusConflict},
	{heldUnknown, "project_in_use", http.StatusConflict},
	{heldMark, "root_unavailable", http.StatusServiceUnavailable},
	{heldReplaced, "folder_replaced", http.StatusConflict},
	{heldGit, "unsaved_work", http.StatusConflict},
	{heldChanged, "folder_changed", http.StatusConflict},
}

// refuseTrash answers a wish of the user that did not work. The answer has no cause, so
// that is logged.
func (e *engine) refuseTrash(w http.ResponseWriter, r *http.Request, p project, holds []projectHold, err error) {
	active, unsaved := e.stillActive(p)
	switch {
	case errors.Is(err, errMovePending):
		emitProjectDeleteFailed(p, err, true)
		respondError(w, r, movePending("The move of the folder "+filepath.Dir(p.Path)+" to the trash"))
		return
	case unsaved != nil: // a save failed, this one or another, and no state is sure
		respondError(w, r, unsaved)
		return
	case p.State == projectActive && !active: // another request or a sweep was first
		respondError(w, r, newScheduleError(http.StatusConflict, "not_ready", "This project is not active any more: another request or the end of its days was first. Read the project again to see its state."))
		return
	case errors.Is(err, errProjectChanged):
		respondError(w, r, projectRevisionChanged())
		return
	case err != nil:
		respondError(w, r, err)
		return
	}
	refused := e.trashRefusal(p, holds)
	for _, hold := range holds {
		switch {
		case hold.word == heldNotMoved:
			emitProjectDeleteFailed(p, hold.cause, false)
		case hold.cause != nil:
			failedRequest(r, refused.Status, hold.cause)
		}
	}
	respondError(w, r, refused)
}

// movePending is the answer when a move began and could not be ended.
func movePending(what string) *scheduleError {
	issue := newScheduleError(http.StatusServiceUnavailable, "root_unavailable", what+" began and could not be ended. NightAgent ends it within the hour, or after a restart. Check that the disk of the projects folder answers.")
	issue.Retryable = true
	return issue
}

// movesNothingNow is the answer while projectsMayMove is closed.
func movesNothingNow() *scheduleError {
	issue := newScheduleError(http.StatusServiceUnavailable, "projects_unavailable", "NightAgent is starting or stopping, or it cannot be sure of its queue, schedules, projects or runs, so it moves no folder now. Try again in a minute. If it stays so, look in the service log.")
	issue.Retryable = true
	return issue
}

func (e *engine) trashRefusal(p project, holds []projectHold) *scheduleError {
	if slices.ContainsFunc(holds, func(h projectHold) bool {
		return errors.Is(h.cause, errMayNotMove) || errors.Is(h.cause, context.Canceled)
	}) {
		return movesNothingNow()
	}
	words := projectCheck{holds: holds}.words()
	refused := newScheduleError(http.StatusConflict, "not_ready", "")
	for _, refusal := range trashRefusals {
		if slices.Contains(words, refusal.word) {
			refused = newScheduleError(refusal.status, refusal.code, "")
			break
		}
	}
	var sentences []string
	if refused.Code == "project_in_use" {
		if use := e.projectUseNow(p.ID); use.used() {
			refused = projectInUse(use, false)
			sentences = append(sentences, refused.Message)
			words = slices.DeleteFunc(words, func(word string) bool { return word == heldInUse || word == heldUnknown })
		}
	}
	for _, word := range words {
		if sentence := p.heldSentence(word); sentence != "" {
			sentences = append(sentences, sentence)
		}
	}
	if len(sentences) == 0 {
		sentences = []string{"This project is not ready to go to the trash. Read the project again to see its state."}
	}
	refused.Message = oneLine(strings.Join(sentences, " "))
	return refused
}

// restoreProject answers POST /api/projects/{id}/restore.
func (e *engine) restoreProject(w http.ResponseWriter, r *http.Request, id string) {
	tag, err := emptyBodyTag(w, r)
	if err != nil {
		respondError(w, r, err)
		return
	}
	p, err := e.restoreNow(r.Context(), id, tag)
	if err != nil {
		refuseMake(w, r, err)
		return
	}
	e.respondProject(w, r, p)
}

// emptyBodyTag reads a request that has no body but {}, and returns its tag.
func emptyBodyTag(w http.ResponseWriter, r *http.Request) (string, error) {
	if err := readScheduleBody(w, r, &struct{}{}); err != nil {
		return "", err
	}
	return requiredTag(r)
}

// respondProject answers with a project that was saved, as a change does.
func (e *engine) respondProject(w http.ResponseWriter, r *http.Request, p project) {
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	w.Header().Set("ETag", projectTag(p))
	respond(w, projectAdded{e.withUse(projectItems(r.Context(), []project{p}, s))[0], []string{}})
}

// projectToRestore is projectToMove for a project in the trash that nothing moves.
func (e *engine) projectToRestore(id, tag string) (project, error) {
	p, err := e.projectToMove(id, tag)
	if err == nil && (p.State != projectStateTrashed || p.Trash == nil || p.moving()) {
		err = notRestorable()
	}
	return p, err
}

func notRestorable() *scheduleError {
	return newScheduleError(http.StatusConflict, "not_ready", "Only a project in the trash can be restored, and not while its folder is moved or deleted.")
}

// restoreNow moves the folder back. The files in it may have changed in the trash,
// because the user wants them back as they are.
func (e *engine) restoreNow(ctx context.Context, id, tag string) (project, error) {
	if _, err := e.projectToRestore(id, tag); err != nil { // no wait for a move of this project
		return project{}, err
	}
	e.projectMoves.Lock()
	defer e.projectMoves.Unlock()
	p, err := e.projectToRestore(id, tag)
	if err != nil {
		return project{}, err
	}
	name, err := p.trashName()
	if err != nil {
		return p, restoreRefused(p, err)
	}
	root, err := e.projectRoot(p)
	if err != nil {
		return p, restoreRefused(p, err)
	}
	defer func() { _ = root.Close() }()
	err = e.inMeasureTime(p.Path, func(context.Context) error {
		if err := errors.Join(checkTrashFolder(root), madeIn(root, name, p.Box)); err != nil {
			return err
		}
		taken, err := hasName(root, p.ID)
		if taken {
			err = errNameTaken
		}
		return err
	})
	if err != nil {
		return p, restoreRefused(p, err)
	}
	begun, err := e.beginRestore(ctx, p, tag)
	if err != nil {
		if _, unsaved := e.projectsNow(); unsaved != nil { // the save failed, and its fault has the words for the user
			err = unsaved
		}
		return p, err
	}
	trashStep("restoring")
	failed := e.moveBox(root, begun, name, begun.ID)
	trashStep("returned")
	restored, err := e.endRestore(root, begun, failed)
	if err != nil {
		if errors.Is(err, errMovePending) {
			emitProjectDeleteFailed(p, err, true)
		}
		return p, restoreRefused(p, err)
	}
	return restored, nil
}

// beginRestore saves that the folder comes back, when nothing stops it any more.
func (e *engine) beginRestore(ctx context.Context, p project, tag string) (project, error) {
	e.projectSaves.Lock()
	defer e.projectSaves.Unlock()
	return e.saveEntry("restore", p, func(now project, _ *settings) (project, error) {
		switch {
		case projectTag(now) != `"`+tag+`"`:
			return now, projectRevisionChanged()
		case !sameBox(now, p) || now.State != p.State || now.Trash == nil || now.Trash.Name != p.Trash.Name || now.moving():
			return now, notRestorable()
		case !e.projectsMayMove():
			return now, movesNothingNow()
		case ctx.Err() != nil:
			return now, ctx.Err()
		}
		trash := *now.Trash
		trash.Restoring = true
		now.Trash = &trash
		return now, nil
	})
}

// endRestore ends a restore that began, also one that a stop cut short: it looks where
// the box is, and moves nothing. failed is why the rename did not work, when that is
// known. The caller holds projectMoves.
func (e *engine) endRestore(root *os.Root, p project, failed error) (project, error) {
	there, err := e.boxInTrash(root, p)
	if err != nil {
		return p, &moveError{"look", err}
	}
	if there {
		if _, err = e.saveMoved(root, p, "restore", true, notRestoring); err != nil {
			return p, err
		}
		if failed == nil {
			failed = errors.New("the folder is still in the trash")
		}
		return p, failed
	}
	lost := e.inMeasureTime(p.Path, func(context.Context) error { return madeIn(root, p.ID, p.Box) })
	switch {
	case errors.Is(lost, errBoxOther), errors.Is(lost, errBoxMissing):
		if _, err = e.saveMoved(root, p, "restore", false, notRestoring); err != nil {
			return p, err
		}
		return p, lost
	case lost != nil:
		return p, &moveError{"look", lost}
	}
	restored, err := e.saveMoved(root, p, "restore", false, func(p *project) {
		p.State, p.Trash, p.Clock = projectActive, nil, nil
		p.Edited = projectNow().UTC().Truncate(time.Second)
	})
	if err != nil {
		return p, err
	}
	events.emit(projectRestored, where{}, "The folder of the project "+p.Name+" came back from the trash", fields{"project": p.ID})
	trashStep("restored")
	return restored, nil
}

func notRestoring(p *project) {
	trash := *p.Trash
	trash.Restoring = false
	p.Trash = &trash
}

// restoreRefused is the answer to a restore that did not work, with the cause for the
// log.
func restoreRefused(p project, err error) error {
	box, trash := filepath.Dir(p.Path), p.trashPath()
	replaced := func(message string) *scheduleError {
		return newScheduleError(http.StatusConflict, "folder_replaced", message)
	}
	var issue *scheduleError
	switch {
	case errors.Is(err, errMovePending):
		issue = movePending("The restore of the folder " + box)
	case errors.Is(err, errNameTaken):
		issue = newScheduleError(http.StatusConflict, "folder_taken", "Something else is at "+box+" now, so the folder "+trash+" cannot go back there. Move it away, then restore the project again.")
	case errors.Is(err, errTrashName):
		issue = replaced("The list of projects has no right name for the folder of this project in " + trash + ", so NightAgent moves nothing. Look for the folder there and move it yourself.")
	case errors.Is(err, errBoxElsewhere):
		issue = replaced("The folder of this project was in " + filepath.Dir(box) + ", which is not the projects folder of the settings. Correct folders.projects, then restore the project again.")
	case errors.Is(err, errBoxOther), errors.Is(err, errBoxMissing):
		issue = replaced("The folder " + trash + " is gone, or it is not the one that NightAgent made for this project. Bring the right folder back, then restore the project again.")
	case errors.As(err, &issue): // the projects folder itself
		return err
	default:
		issue = newScheduleError(http.StatusServiceUnavailable, "root_unavailable", "The folder "+trash+" could not be moved back to "+box+". Check that the disk answers and that NightAgent may write in the projects folder. Then try again.")
		issue.Retryable = true
	}
	return fmt.Errorf("%w (%w)", issue, err)
}

// keepProject answers POST /api/projects/{id}/keep: a temporary project becomes one
// that stays. It moves nothing.
func (e *engine) keepProject(w http.ResponseWriter, r *http.Request, id string) {
	tag, err := emptyBodyTag(w, r)
	if err != nil {
		respondError(w, r, err)
		return
	}
	var kept project
	var saved, expiring bool
	_, err = e.changeProjects("keep", func(disk projectsDisk) (projectsDisk, error) {
		i := slices.IndexFunc(disk.Projects, func(p project) bool { return p.ID == id && p.State != projectStateRemoved })
		if i < 0 {
			return disk, projectNotFound()
		}
		kept = disk.Projects[i]
		switch {
		case projectTag(kept) != `"`+tag+`"`:
			return disk, projectRevisionChanged()
		case kept.State != projectActive:
			return disk, newScheduleError(http.StatusConflict, "not_ready", "Only an active project can be kept. Restore a project that is in the trash first. A project whose folder is being deleted cannot come back.")
		case kept.Temporary == nil:
			return disk, errNotSaved
		}
		_, warnDays := e.sweepAllowed()
		now := projectNow()
		expiring = kept.isTemporary() && kept.standing(kept.end(now, warnDays), now, warnDays) != nil
		kept.Temporary, kept.Clock, kept.Edited, saved = nil, nil, now.UTC().Truncate(time.Second), true
		disk.Projects[i] = kept // projectsNow gave a copy of the list
		return disk, nil
	})
	if err != nil {
		respondError(w, r, err)
		return
	}
	if saved {
		events.emit(projectKept, where{}, "The project "+kept.Name+" is not temporary any more, so it stays", fields{"project": kept.ID, "was_expiring": expiring})
	}
	e.respondProject(w, r, kept)
}
