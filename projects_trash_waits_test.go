package main

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// Two moves have made their check, and one waits for the other: it looks at the project
// again, and does not say that the folder is lost.
func TestProjectTrashWaited(t *testing.T) {
	t.Run("two DELETE", func(t *testing.T) {
		m := newBoxMove(t, true)
		bothChecked(t)
		first, second := twoAtOnce(m.start, m.start)
		if first.Code != 200 {
			first, second = second, first
		}
		m.wantAnswer("the first", first, 200, "")
		m.wantAnswer("the second", second, 409, "not_ready")
	})
	t.Run("a DELETE whose own check comes after the move", func(t *testing.T) {
		m := newBoxMove(t, true)
		stale := savedProject(t, m.s, "shop")
		m.wantAnswer("the first", m.start(), 200, "")
		holds := m.e.projectHeld(stale, true, projectNow).holds
		if len(holds) == 0 {
			t.Fatal("the check finds no reason, and the folder is gone")
		}
		late := httptest.NewRecorder()
		m.e.refuseTrash(late, httptest.NewRequest("DELETE", "/api/projects/shop", nil), stale, holds, nil)
		m.wantAnswer("the second", late, 409, "not_ready")
		if !strings.Contains(late.Body.String(), "not active any more") {
			t.Errorf("it answered %s", late.Body)
		}
	})
	t.Run("a sweep behind a DELETE", func(t *testing.T) {
		m := newBoxMove(t, false)
		user := *m
		user.byUser = true
		atMove(t, "checked", func() { m.wantAnswer("the DELETE", user.start(), 200, "") })
		m.start()
		p := savedProject(t, m.s, "shop")
		if p.State != projectStateTrashed || p.Trash.Why != trashUser || p.Clock != nil && len(p.Clock.Held) != 0 || m.told() != "" {
			t.Errorf("the project is %s with the clock %+v, and the events say %q", p.State, p.Clock, m.told())
		}
	})
}

// A gate that closes after the check says nothing about the project.
func TestProjectTrashGateCloses(t *testing.T) {
	bothWishes(t, func(t *testing.T, byUser bool) {
		m := newBoxMove(t, byUser)
		atMove(t, "checked", m.engine(func(e *engine) { e.recurring.lastScan = time.Time{} }))
		box := lstatInode(t, m.box())
		answer := m.start()
		m.wantSettled("after the move", projectActive, box)
		if m.wantAnswer("after the move", answer, 503, "projects_unavailable"); m.told() != "" {
			t.Errorf("the events say %q", m.told())
		}
	})
}

// The trash becomes a link to a folder of the user between the check and the rename:
// nothing goes there, and the move ends when the link is gone.
func TestProjectTrashFolderSwapped(t *testing.T) {
	bothWishes(t, func(t *testing.T, byUser bool) {
		m := newBoxMove(t, byUser)
		box := lstatInode(t, m.box())
		m.folder("mine")
		atMove(t, "trashing", func() {
			must(t, os.Rename(m.under(trashFolder), m.under("trash-away")))
			must(t, os.Symlink("mine", m.under(trashFolder)))
		})
		answer := m.start()
		if entries, err := os.ReadDir(m.under("mine")); err != nil || len(entries) != 0 || lstatInode(t, m.box()) != box {
			t.Fatalf("the folder of the user has %v, %v", entries, err)
		}
		m.wantAnswer("with the link", answer, 503, "root_unavailable")
		must(t, os.Remove(m.under(trashFolder)))
		must(t, os.Rename(m.under("trash-away"), m.under(trashFolder)))
		m.nextSweep()
		m.wantSettled("without the link", map[bool]string{true: projectActive, false: projectStateTrashed}[byUser], box)
	})
}

// The answer names the folder in the trash, and the log promises no new try for a wish
// of the user.
func TestProjectTrashWords(t *testing.T) {
	t.Run("the name is taken", func(t *testing.T) {
		m := newBoxMove(t, true)
		atMove(t, "renamed", func() { m.newFile(m.boxNow()); m.folder("shop") })
		answer := m.start()
		if p := savedProject(t, m.s, "shop"); answer.Code != 409 || p.Trash == nil || !strings.Contains(answer.Body.String(), p.trashPath()) {
			t.Errorf("it answered %d %s, and the folder is at %s", answer.Code, answer.Body, p.trashPath())
		}
	})
	t.Run("the trash is a file", func(t *testing.T) {
		for _, byUser := range []bool{true, false} {
			m := newBoxMove(t, byUser)
			write(t, m.under(trashFolder), "a file")
			m.start()
			failed := m.got.named("project.delete_failed")
			if len(failed) != 1 || strings.Contains(failed[0].Message, "within the hour") == byUser {
				t.Errorf("by the user %t: %+v", byUser, failed)
			}
		}
	})
	t.Run("the folder is nowhere", func(t *testing.T) {
		m := newBoxMove(t, false)
		m.stopMove("renamed")
		lost := m.listed().trashPath()
		must(t, os.RemoveAll(lost))
		m.again()
		failed := m.got.named("project.delete_failed")
		if len(failed) != 1 || !strings.Contains(fieldText(failed[0].Data["err"]), lost) {
			t.Errorf("the log does not say where the folder was: %+v", failed)
		}
	})
}
