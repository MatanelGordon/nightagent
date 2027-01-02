package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

var commandsWithArguments = []string{"claude-setup", "claude-import", "schedule", "mcp"}

func main() {
	if err := cli(); err != nil {
		var logged loggedError
		if !errors.As(err, &logged) { // The service wrote it to the journal already.
			log.Print(err)
		}
		os.Exit(1)
	}
}
func cli() error {
	flags := flag.NewFlagSet("nightagent", flag.ContinueOnError)
	file := flags.String("config", "nightagent.yaml", "configuration file")
	environment := flags.String("environment", "", "file with NAME=value lines to run with, such as the nightagent.env that systemd reads")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: nightagent [-config PATH] [-environment PATH] {serve|run-now|validate|doctor|diagnostics|claude-setup [-dry-run] [-settings PATH]|claude-import [-settings-from PATH] [-env-from PATH]|schedule {list|add|enable|disable}|mcp --url URL --token-file PATH|version}")
		flags.PrintDefaults()
	}
	if err := flags.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() < 1 || flags.NArg() != 1 && !slices.Contains(commandsWithArguments, flags.Arg(0)) {
		flags.Usage()
		return errors.New("select a command")
	}
	command := flags.Arg(0)
	if command == "version" {
		fmt.Println("NightAgent " + version)
		return nil
	}
	if command == "mcp" { // It runs where the client is, which needs no configuration file.
		ctx, cancel := stopContext()
		defer cancel()
		return runMCPBridge(ctx, flags.Args()[1:], os.Stdin, os.Stdout, os.Stderr)
	}
	path, err := filepath.Abs(*file)
	if err != nil {
		return err
	}
	if *environment != "" {
		if err = setEnvironment(*environment); err != nil {
			return beforeStart(command, err)
		}
	}
	s, err := loadSettings(path)
	if err != nil {
		return beforeStart(command, err)
	}
	if command == "schedule" { // Before signals are caught, so Ctrl-C ends a half-typed prompt.
		return runSchedule(context.Background(), s, flags.Args()[1:])
	}
	ctx, cancel := stopContext()
	defer cancel()
	switch command {
	case "serve":
		return serve(ctx, s, net.Listen)
	case "run-now":
		return runNow(ctx, s)
	case "validate":
		return validateCommand(ctx, s)
	case "doctor":
		return doctor(ctx, s)
	case "diagnostics":
		return diagnostics(s)
	case "claude-setup":
		return runClaudeSetup(ctx, s, flags.Args()[1:])
	case "claude-import":
		return runClaudeImport(s, flags.Args()[1:])
	default:
		flags.Usage()
		return fmt.Errorf("unknown command %q", command)
	}
}

// validateCommand checks the configuration, the prompts and the schedules.
func validateCommand(ctx context.Context, s *settings) error {
	if err := validateSourceEnvironment(s); err != nil {
		return err
	}
	warnOutputDir(s)
	if err := s.dirs(); err != nil {
		return err
	}
	issues, failures, err := validateSourcePrompts(ctx, s)
	if err != nil {
		return err
	}
	for _, issue := range issues {
		fmt.Println(issue)
	}
	invalid, err := validateSchedules(ctx, s)
	if err != nil {
		return err
	}
	if failures += invalid; failures != 0 {
		return fmt.Errorf("%d invalid prompts", failures)
	}
	if len(s.storedSources) == 0 {
		fmt.Println("Configuration and inbox valid")
	} else {
		fmt.Println("Configuration and sources valid")
	}
	return nil
}

// warnOutputDir prints why harness.output_dir could not be checked. The service
// starts with it, so it is no failure.
func warnOutputDir(s *settings) {
	if s.outputProblem != nil {
		fmt.Println("WARN " + s.outputProblem.Error())
	}
}

func validateSourceEnvironment(s *settings) error {
	var problems []error
	if len(s.unknownSourceEnv) > 0 {
		problems = append(problems, fmt.Errorf("source environment variables do not match configured sources: %s", strings.Join(s.unknownSourceEnv, ", ")))
	}
	if len(s.unknownModelEnv) > 0 {
		problems = append(problems, fmt.Errorf("model environment variables do not match configured models: %s", strings.Join(s.unknownModelEnv, ", ")))
	}
	return errors.Join(problems...)
}

func validateSourcePrompts(ctx context.Context, s *settings) ([]string, int, error) {
	var issues []string
	failures := 0
	for _, config := range s.sourceList() {
		if !config.Enabled || config.Kind != "folder" {
			continue
		}
		src, err := openFolderSource(config, sourceEnv{Settings: s})
		if err != nil {
			return nil, failures, err
		}
		entries, err := src.List(ctx)
		if err != nil {
			return nil, failures, fmt.Errorf("source %s: %w", config.ID, err)
		}
		list, err := checkPrompts(s, entries, func(entry sourceEntry) ([]byte, error) {
			raw, _, err := src.Read(ctx, entry)
			return raw, err
		}, src)
		if err != nil {
			return nil, failures, fmt.Errorf("source %s: %w", config.ID, err)
		}
		for _, p := range list {
			if p.Issue == "" {
				continue
			}
			name := p.Name
			if config.ID != defaultSourceID {
				name = config.ID + "/" + name
			}
			issues = append(issues, fmt.Sprintf("%s: %s", name, p.Issue))
			if !p.Ignored {
				failures++
			}
		}
	}
	return issues, failures, nil
}

// beforeStart is an error before the settings are known. For the service and
// run-now it is their service.failed, in the journal.
func beforeStart(command string, err error) error {
	if command == "serve" || command == "run-now" {
		return startFailed(err)
	}
	return err
}

// stopContext ends when systemd or the terminal asks NightAgent to stop. A
// second signal during the stop is caught too, so the stop stays orderly.
func stopContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func doctor(ctx context.Context, s *settings) error {
	var failures []error
	check := func(name string, err error) {
		if err != nil {
			fmt.Printf("FAIL %s: %v\n", name, err)
			failures = append(failures, err)
		} else {
			fmt.Printf("OK %s\n", name)
		}
	}
	check("harness executable ("+harnessName(s)+")", checkHarness(s))
	for _, line := range harnessSummary(s) {
		fmt.Println("   " + line)
	}
	if warning := harnessWarning(s); warning != "" {
		fmt.Println("WARN " + warning)
	}
	if warning := modelURLCredentialWarning(s); warning != "" {
		fmt.Println("WARN " + warning)
	}
	warnOutputDir(s)
	if !otherHarness(s.list("harness", "command")) {
		if target, err := settingsTarget(""); err != nil {
			check("Claude settings", err)
		} else if note, err := inspectClaudeSettings(target, os.Getenv); note != "" && err == nil {
			fmt.Printf("NOTE %s.\n", note)
		} else {
			check("Claude settings "+target, err)
		}
	}
	err := s.dirs()
	check("share folders", err)
	if err == nil {
		for _, key := range shareFolders {
			check(key+" writable", writable(s.folder(key)))
		}
	}
	for _, folder := range checkFolders(ctx, s, s, s).Folders {
		for _, issue := range folder.Issues {
			fmt.Printf("WARN folders.%s: %s\n", folder.Key, issue.Text)
		}
	}
	for _, config := range s.sourceList() {
		if !config.Enabled {
			continue
		}
		kind, ok := sourceKindNamed(config.Kind)
		if !ok || kind.Open == nil {
			check("source "+config.ID+" open", fmt.Errorf("kind %s is unavailable", config.Kind))
			continue
		}
		src, openErr := kind.Open(config, sourceEnv{Settings: s, StateDir: filepath.Join(s.folder("results"), ".sources", config.ID)})
		if openErr != nil {
			check("source "+config.ID+" open", openErr)
			continue
		}
		checkCtx, cancel := sourceTimeout(ctx, config.Timeout)
		health := src.Check(checkCtx)
		cancel()
		failed := false
		for _, result := range health.Checks {
			var resultErr error
			if !result.OK {
				failed = true
				detail := result.Detail
				if detail == "" {
					detail = "check failed"
				}
				resultErr = errors.New(detail)
			}
			check("source "+config.ID+" "+result.Name, resultErr)
		}
		if !health.OK && !failed {
			check("source "+config.ID, errors.New("check failed"))
		}
		for _, warning := range health.Warnings {
			fmt.Printf("WARN source %s: %s\n", config.ID, warning)
		}
	}
	err = os.MkdirAll(s.folder("logs"), 0750) // The log makes its folder too, and runs without it.
	if err == nil {
		err = writable(s.folder("logs"))
	}
	check("logs writable", err)
	if s.flag("recurring", "enabled") {
		check("scheduled folder", errors.Join(s.prepareScheduled(), checkLocking(s.folder("scheduled"))))
	}
	if s.flag("recurring", "scripts_enabled") {
		check("schedule scripts", checkScripts(ctx))
	}
	fmt.Printf("OK timezone: %s\n", s.zone)
	for _, name := range templateSettings {
		section, key, _ := strings.Cut(name, ".")
		if s.str(section, key) == "" { // An empty note is no note.
			continue
		}
		if name == "harness.output_note" { // a file that cannot be used is no failure: the built-in text stands in
			doctorOutputNote(s)
			continue
		}
		_, _, err := s.readTemplate(section, key)
		check(name, err)
	}
	if model, ok := s.modelFor("report"); ok {
		start := time.Now()
		_, err := testModel(ctx, s)
		check(fmt.Sprintf("model %s (%s)", model.Model, time.Since(start).Round(time.Millisecond)), err)
	} else {
		fmt.Println("No model is assigned to Report generation. Reports will remain queued.")
	}
	return errors.Join(failures...)
}

// doctorOutputNote says whether the file of the output note can be used.
func doctorOutputNote(s *settings) {
	if _, file, problem := outputNoteText(s); problem != nil {
		fmt.Printf("WARN harness.output_note: %s cannot be used: %v. The built-in text is used.\n", file, problem)
	} else {
		fmt.Println("OK harness.output_note")
	}
}

// writable creates and removes a file in dir.
func writable(dir string) error {
	f, err := os.CreateTemp(dir, ".doctor-*")
	if err != nil {
		return err
	}
	f.Close()
	return os.Remove(f.Name())
}
