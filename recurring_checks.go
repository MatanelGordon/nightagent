package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

// validateSchedules prints every problem in the scheduled folder and returns how
// many there are. Scripts are parsed but never run.
func validateSchedules(ctx context.Context, s *settings) (int, error) {
	if s.checkScheduledFolder(filepath.Abs) != nil {
		return 0, nil // It is another folder. The settings refuse this once the feature is on.
	}
	found, issues, err := scanSchedules(s.folder("scheduled"))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	scripts, err := newScriptRunner()
	if err != nil {
		return 0, err
	}
	problems := []string{}
	for _, issue := range issues {
		problems = append(problems, issue.Entry+": "+issue.Issue.Message)
	}
	for id, d := range found {
		if d.Issue != nil {
			problems = append(problems, id+": "+d.Issue.Message)
		} else if d.Files.Script != nil {
			if err := scripts.check(ctx, d.Files.Script); err != nil {
				problems = append(problems, id+": "+err.Error())
			}
		}
	}
	slices.Sort(problems)
	for _, problem := range problems {
		fmt.Println("scheduled/" + problem)
	}
	return len(problems), nil
}

// checkLocking tries an advisory lock on a throwaway file, so it never disturbs
// the lock of a running service.
func checkLocking(dir string) error {
	f, err := os.CreateTemp(dir, ".doctor-*")
	if err != nil {
		return err
	}
	f.Close()
	defer os.Remove(f.Name())
	first, err := lockFile(f.Name())
	if err != nil {
		return err
	}
	defer first.Close()
	second, err := lockFile(f.Name())
	if err == nil {
		second.Close()
		return errors.New("the filesystem does not enforce advisory locks")
	}
	if !errors.Is(err, syscall.EWOULDBLOCK) {
		return err
	}
	return nil
}

// checkScripts proves that this host can start the script child and that the
// memory limit stops it. It never touches a user's script.
func checkScripts(ctx context.Context) error {
	scripts, err := newScriptRunner()
	if err != nil {
		return err
	}
	now := time.Now()
	if _, err = scripts.next(ctx, scripts.live, []byte(`print(new Date(Date.now() + 60000).toISOString())`), "UTC", now); err != nil {
		return err
	}
	_, err = scripts.next(ctx, scripts.live, []byte(`let text = "x"; for (;;) text += text`), "UTC", now)
	var issue *scheduleError
	if !errors.As(err, &issue) || issue.Code != "script_limit" {
		return errors.New("the script memory limit is not enforced on this host")
	}
	return nil
}

// recurringDiagnostics summarises the saved state without names or contents.
func recurringDiagnostics(s *settings, now time.Time) map[string]any {
	summary := map[string]any{
		"enabled": s.flag("recurring", "enabled"), "scripts_enabled": s.flag("recurring", "scripts_enabled"), "scan_interval": s.str("recurring", "scan_interval"),
	}
	records, damaged, err := loadScheduleRecords(s)
	if err != nil {
		summary["state_error"] = "unreadable"
		return summary
	}
	counts := map[string]int{"damaged": len(damaged)}
	var next time.Time
	for _, record := range records {
		switch {
		case record.Retired:
			counts["retired"]++
		case record.Issue != nil:
			counts["blocked"]++
		case record.due(now):
			counts["waiting"]++
		case !record.Next.IsZero():
			counts["scheduled"]++
		default:
			counts["idle"]++
		}
		if !record.Next.IsZero() && (next.IsZero() || record.Next.Before(next)) {
			next = record.Next
		}
	}
	summary["schedules"], summary["next_due"] = counts, optionalTime(next)
	if record := optionalTime(next); record != nil && now.After(next) {
		summary["oldest_waiting_seconds"] = int(now.Sub(next).Seconds())
	}
	return summary
}
