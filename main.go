package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var commandsWithArguments = []string{"claude-setup", "claude-import", "schedule"}

func main() {
	if err := cli(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
func cli() error {
	flags := flag.NewFlagSet("nightagent", flag.ContinueOnError)
	file := flags.String("config", "nightagent.yaml", "configuration file")
	environment := flags.String("environment", "", "file with NAME=value lines to run with, such as the nightagent.env that systemd reads")
	flags.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: nightagent [-config PATH] [-environment PATH] {serve|run-now|validate|doctor|diagnostics|claude-setup [-dry-run] [-settings PATH]|claude-import [-settings-from PATH] [-env-from PATH]|schedule {list|add|enable|disable}|version}")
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
	if command == scriptCommand { // Internal: the isolated child that evaluates next.js.
		return runScriptChild(os.Stdin, os.Stdout)
	}
	if command == "version" {
		fmt.Println("NightAgent " + version)
		return nil
	}
	path, err := filepath.Abs(*file)
	if err != nil {
		return err
	}
	if *environment != "" {
		if err = setEnvironment(*environment); err != nil {
			return err
		}
	}
	s, err := loadSettings(path)
	if err != nil {
		return err
	}
	if command == "schedule" { // Before signals are caught, so Ctrl-C ends a half-typed prompt.
		return runSchedule(context.Background(), s, flags.Args()[1:])
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	switch command {
	case "serve":
		e, err := openEngine(s)
		if err != nil {
			return err
		}
		defer e.close()
		if err = e.startRecurring(); err != nil { // The inbox must keep working.
			log.Printf("recurring prompts are unavailable: %v", err)
		}
		address := net.JoinHostPort(s.str("server", "bind"), strconv.Itoa(s.integer("server", "port")))
		srv := &http.Server{Addr: address, Handler: e.handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
		go func() {
			<-ctx.Done()
			shutdown, done := context.WithTimeout(context.Background(), 4*time.Second)
			defer done()
			srv.Shutdown(shutdown)
		}()
		listener, err := net.Listen("tcp", address)
		if err != nil {
			return err
		}
		log.Printf("NightAgent %s listening on %s%s", version, listener.Addr(), s.str("server", "base_path"))
		if err = srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case "run-now":
		return runNow(ctx, s)
	case "validate":
		if err = s.dirs(); err != nil {
			return err
		}
		list, err := scanPrompts(s, s.folder("inbox"))
		if err != nil {
			return err
		}
		failures := 0
		for _, p := range list {
			if p.Issue != "" {
				fmt.Printf("%s: %s\n", p.Name, p.Issue)
				if !p.Ignored {
					failures++
				}
			}
		}
		invalid, err := validateSchedules(ctx, s)
		if err != nil {
			return err
		}
		if failures += invalid; failures != 0 {
			return fmt.Errorf("%d invalid prompts", failures)
		}
		fmt.Println("Configuration and inbox valid")
		return nil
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
func runNow(ctx context.Context, s *settings) error {
	e, err := openEngine(s)
	if err != nil {
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		client := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		host := s.str("server", "bind")
		if host == "" || host == "0.0.0.0" {
			host = "127.0.0.1"
		}
		if host == "::" {
			host = "::1"
		}
		url := "http://" + net.JoinHostPort(host, strconv.Itoa(s.integer("server", "port"))) + s.str("server", "base_path") + "/api/runs"
		req, err := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader("{}"))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if username := s.str("server", "username"); username != "" {
			req.SetBasicAuth(username, s.str("server", "password"))
		}
		response, err := client.Do(req)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode != 201 {
			return fmt.Errorf("server rejected run request: %s", response.Status)
		}
		fmt.Println("Run queued in the NightAgent service")
		return nil
	}
	defer e.close()
	e.mu.Lock()
	r, err := e.start(time.Now())
	e.mu.Unlock()
	if err != nil {
		return err
	}
	fmt.Println("Started", r.ID)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			e.mu.Lock()
			finished := !r.Finished.IsZero()
			if s.str("report", "url") != "" {
				for _, p := range r.Steps {
					if p.Report == "generating" || p.Report == "queued" && p.ReportNext.IsZero() {
						finished = false
					}
				}
			}
			fault := e.fault
			e.mu.Unlock()
			if fault != nil {
				return fault
			}
			if finished {
				fmt.Println("Finished", r.ID)
				return nil
			}
		}
	}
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
	if !otherHarness(s.list("harness", "command")) {
		if target, err := settingsTarget(""); err != nil {
			check("Claude settings", err)
		} else if note, err := inspectClaudeSettings(target, os.Getenv); note != "" && err == nil {
			fmt.Printf("NOTE %s.\n", note)
		} else {
			check("Claude settings "+target, err)
		}
	}
	_, err := exec.LookPath(s.str("chains", "git_command"))
	check("Git executable", err)
	err = s.dirs()
	check("share folders", err)
	if err == nil {
		for _, key := range shareFolders {
			check(key+" writable", writable(s.folder(key)))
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
	for _, group := range []struct {
		section string
		keys    []string
	}{{"harness", []string{"night_note", "continue_prompt"}}, {"claude", []string{"settings_wanted", "settings_prompt"}}, {"report", []string{"map_template", "reduce_template", "final_template", "html_template"}}} {
		for _, key := range group.keys {
			_, err := os.ReadFile(s.path(s.str(group.section, key)))
			check(key, err)
		}
	}
	if s.str("report", "url") != "" {
		start := time.Now()
		_, err := testModel(ctx, s)
		check(fmt.Sprintf("vLLM %s (%s)", s.str("report", "model"), time.Since(start).Round(time.Millisecond)), err)
	} else {
		fmt.Println("vLLM URL is unset. Reports will remain queued.")
	}
	return errors.Join(failures...)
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
