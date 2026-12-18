package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode"
)

const (
	recurringOffNote = "Recurring prompts are off. Set recurring.enabled to true to run them."
	listedDateLayout = "Mon 2 Jan 2006 15:04 MST"
)

// runSchedule handles `nightagent schedule`. It edits the schedule folders, as a
// person would, so it works with or without a running service.
func runSchedule(ctx context.Context, s *settings, args []string) error {
	if len(args) == 0 {
		args = []string{""}
	}
	switch action, rest := args[0], args[1:]; action {
	case "list":
		if len(rest) != 0 {
			return errors.New("schedule list takes no arguments")
		}
		return listSchedules(s)
	case "add":
		return addSchedule(ctx, s, rest)
	case "enable", "disable":
		if len(rest) != 1 {
			return fmt.Errorf("schedule %s takes one ID", action)
		}
		return switchSchedule(ctx, s, rest[0], action == "enable")
	}
	return errors.New("choose a schedule action: list, add, enable or disable")
}

// checkAccount stops root from writing files that the service account could not
// read. That account owns the results, or the share before the first start.
func checkAccount(s *settings, uid int) error {
	info, err := os.Stat(s.folder("results"))
	if err != nil {
		info, err = os.Stat(s.path(s.str("folders", "share")))
	}
	if uid != 0 || err != nil {
		return nil
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); ok && owner.Uid != 0 {
		return fmt.Errorf("run this as the account that runs NightAgent (user ID %d), for example with sudo -u", owner.Uid)
	}
	return nil
}

func addSchedule(ctx context.Context, s *settings, args []string) error {
	input, err := parseNewSchedule(s, args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	d, err := input.definition()
	if err != nil {
		return err
	}
	first, err := firstDateFor(ctx, s, d)
	if err != nil {
		return err
	}
	if err = checkAccount(s, os.Geteuid()); err != nil {
		return err
	}
	if err = errors.Join(s.dirs(), s.prepareScheduled()); err != nil {
		return err
	}
	if err = createDefinition(s.folder("scheduled"), d.ID, d.Files); err != nil {
		return err
	}
	printSchedule(s, "Added", d, first)
	return nil
}

// parseNewSchedule turns the words after `schedule add` into the same input that
// the API takes.
func parseNewSchedule(s *settings, args []string) (scheduleInput, error) {
	flags := flag.NewFlagSet("schedule add ID", flag.ContinueOnError)
	prompt := flags.String("prompt", "", "the prompt text")
	file := flags.String("file", "", "read the prompt from this file, or from standard input with -")
	name := flags.String("name", "", "display name (default the ID)")
	zone := flags.String("timezone", s.str("schedule", "timezone"), "IANA time zone")
	disabled := flags.Bool("disabled", false, "save it without turning it on")
	rule := scheduleRule{}
	flags.StringVar(&rule.At, "at", "", "local time such as 09:00, every day or on -days")
	days := flags.String("days", "", "weekdays for -at, such as Monday,Thursday")
	flags.StringVar(&rule.Expression, "cron", "", "cron expression with five fields, in quotes")
	flags.StringVar(&rule.Every, "every", "", "fixed interval such as 90m, 6h or 2d")
	flags.StringVar(&rule.Anchor, "anchor", "", "date that -every counts from, such as 2026-12-18T08:00:00Z (default now)")
	script := flags.String("script", "", "JavaScript file that prints the next date")
	ids, err := parseWithIDs(flags, args)
	if err != nil {
		return scheduleInput{}, err
	}
	if len(ids) != 1 {
		return scheduleInput{}, errors.New("schedule add takes one ID, such as monday-review")
	}
	if (*prompt == "") == (*file == "") {
		return scheduleInput{}, errors.New("give the prompt with either -prompt or -file")
	}
	if *days != "" {
		rule.Days = strings.Split(strings.ReplaceAll(*days, " ", ""), ",")
	}
	if rule.Type = ruleTypeFor(rule, *script); rule.Type == "" {
		return scheduleInput{}, errors.New("say when it runs with -at, -days and -at, -cron, -every or -script")
	}
	if rule.Type == "interval" && rule.Anchor == "" {
		rule.Anchor = time.Now().UTC().Format(time.RFC3339)
	}
	input := scheduleInput{ID: ids[0], Prompt: prompt}
	if *name == "" {
		*name = input.ID
	}
	input.Settings, err = scheduleSettings{Version: scheduleVersion, Name: *name, Enabled: !*disabled, Timezone: *zone, Schedule: rule}.encode()
	if err == nil && *file != "" {
		input.Prompt, err = readText(*file)
	}
	if err == nil && *script != "" {
		input.Script, err = readText(*script)
	}
	return input, err
}

// parseWithIDs lets flags stand before or after the ID.
func parseWithIDs(flags *flag.FlagSet, args []string) ([]string, error) {
	ids := []string{}
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		if flags.NArg() == 0 {
			return ids, nil
		}
		ids, args = append(ids, flags.Arg(0)), flags.Args()[1:]
	}
}

// ruleTypeFor derives the type from the flags in use. Combinations that do not
// belong together are refused later, with the other checks of the rule.
func ruleTypeFor(rule scheduleRule, script string) string {
	switch {
	case script != "":
		return "script"
	case rule.Expression != "":
		return "cron"
	case rule.Every != "":
		return "interval"
	case rule.Days != nil:
		return "weekly"
	case rule.At != "":
		return "daily"
	}
	return ""
}

func readText(path string) (*string, error) {
	var b []byte
	var err error
	if path == "-" {
		b, err = io.ReadAll(os.Stdin)
	} else {
		b, err = os.ReadFile(path)
	}
	text := string(b)
	return &text, err
}

// switchSchedule rewrites settings.json alone, so the prompt is never touched.
func switchSchedule(ctx context.Context, s *settings, id string, enabled bool) error {
	if !validScheduleID(id) {
		return notFound()
	}
	current, err := readDefinition(s.folder("scheduled"), id)
	if errors.Is(err, fs.ErrNotExist) {
		return notFound()
	}
	if err != nil {
		return err
	}
	if current.Issue != nil {
		return fmt.Errorf("repair %s first: %w", id, current.Issue)
	}
	if current.Settings.Enabled == enabled {
		fmt.Printf("%s is already %s\n", id, switchedName(enabled))
		return nil
	}
	if err = checkAccount(s, os.Geteuid()); err != nil {
		return err
	}
	settings := current.Settings
	settings.Enabled = enabled
	raw, err := settings.encode()
	if err != nil {
		return err
	}
	d := current.withSettings(raw)
	d.Settings = settings
	verb, first := "Disabled", time.Time{}
	if enabled {
		verb = "Enabled"
		if first, err = firstDateFor(ctx, s, d); err != nil {
			return err
		}
	}
	if err = replaceSettings(s.folder("scheduled"), current, raw); err != nil {
		return err
	}
	printSchedule(s, verb, d, first)
	return nil
}

// replaceSettings writes settings.json unless the schedule changed since it was
// read, for example while its script ran.
func replaceSettings(root string, seen definition, raw []byte) error {
	now, err := readDefinition(root, seen.ID)
	if err != nil {
		return err
	}
	if now.Revision != seen.Revision {
		return errRevisionChanged()
	}
	path := filepath.Join(root, seen.ID, scheduleSettingsFile)
	return atomic(path, raw, modeOf(path, 0640))
}

func switchedName(enabled bool) string {
	if enabled {
		return "enabled"
	}
	return "disabled"
}

func firstDateFor(ctx context.Context, s *settings, d definition) (time.Time, error) {
	scripts, err := newScriptRunner()
	if err != nil {
		return time.Time{}, err
	}
	return scripts.firstDate(ctx, d, definition{}, s.flag("recurring", "scripts_enabled"), time.Now())
}

func printSchedule(s *settings, verb string, d definition, first time.Time) {
	fmt.Printf("%s %s: %s\n", verb, d.ID, d.Settings.Schedule.summary())
	fmt.Println("Folder: " + filepath.Join(s.folder("scheduled"), d.ID))
	if !d.Settings.Enabled {
		fmt.Printf("It is off. To turn it on, run: nightagent schedule enable %s\n", d.ID)
		return
	}
	fmt.Println("Next date: " + listedDate(first, d))
	if !s.flag("recurring", "enabled") {
		fmt.Println(recurringOffNote)
	}
}

func listedDate(t time.Time, d definition) string {
	return inZone(t, d.Settings.Timezone).Format(listedDateLayout)
}

// listSchedules prints one line per schedule, and then every folder that cannot
// be one.
func listSchedules(s *settings) error {
	found, issues, err := scanSchedules(s.folder("scheduled"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(found)+len(issues) == 0 {
		fmt.Println("No schedules yet. Add one with: nightagent schedule add ID")
		return nil
	}
	records, damaged, err := loadScheduleRecords(s)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(found))
	for id := range found {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	table := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "ID\tSTATE\tRUNS\tNEXT DATE")
	for _, id := range ids {
		d := found[id]
		if d.Issue != nil {
			fmt.Fprintf(table, "%s\tinvalid\t-\t%s\n", id, oneLine(d.Issue.Message))
			continue
		}
		next := "-"
		switch {
		case !d.Settings.Enabled || !s.flag("recurring", "enabled"):
		case damaged[id] != nil:
			next = "its saved state cannot be read"
		case d.Settings.Schedule.Type == "script" && !s.flag("recurring", "scripts_enabled"):
			next = errScriptsDisabled().Message
		default:
			next = nextDate(d, records[id], time.Now())
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", id, switchedName(d.Settings.Enabled), oneLine(d.Settings.Schedule.summary()), oneLine(next))
	}
	if err = table.Flush(); err != nil {
		return err
	}
	for _, issue := range issues {
		fmt.Printf("%s: %s\n", issue.Entry, issue.Issue.Message)
	}
	if !s.flag("recurring", "enabled") {
		fmt.Println(recurringOffNote)
	}
	return nil
}

// oneLine keeps text from a file inside its table cell.
func oneLine(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

// nextDate describes the date that the service has stored for an enabled schedule.
func nextDate(d definition, record scheduleRecord, now time.Time) string {
	switch {
	case record.Timing != d.timing():
		return "not seen by the service yet"
	case record.Issue != nil:
		return "stopped: " + record.Issue.Message
	case record.Next.IsZero():
		return "being calculated"
	case record.due(now):
		return listedDate(record.Next, d) + ", waiting"
	}
	return listedDate(record.Next, d)
}
