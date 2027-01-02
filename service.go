package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The two ways NightAgent runs as the one process that owns the share: the
// service, and run-now without a service. Both start in the same order: lock,
// open the log, recover the runs, then work. Both end in the same order: stop
// the work, write the last record, close the log, give the lock back.

const shutdownTimeout = 4 * time.Second

// serve runs the service until ctx ends. listen opens its port.
func serve(ctx context.Context, s *settings, listen func(network, address string) (net.Listener, error)) error {
	e, err := newEngine(s)
	if err != nil {
		return startFailed(err)
	}
	e.mode = "serve"
	address := net.JoinHostPort(s.str("server", "bind"), strconv.Itoa(s.integer("server", "port")))
	listener, err := listen("tcp", address)
	if err != nil {
		e.shutdown("", err)
		return loggedError{err}
	}
	// Only now, with the port open, does work begin.
	e.started(listener.Addr().String(), fmt.Sprintf("NightAgent %s listening on %s%s", version, listener.Addr(), s.str("server", "base_path")))
	e.finishProjects() // before a step can need one of them
	e.startLoop()
	// Until the schedules have loaded, projectsMayMove keeps the loop from the
	// temporary projects.
	if err = e.startRecurring(); err != nil { // The inbox must keep working.
		events.emit(scheduleUnavailable, where{}, "Schedules are off until NightAgent is restarted: "+err.Error(), fields{"err": err})
	}
	serving, stopServing := context.WithCancel(ctx)
	srv := &http.Server{ErrorLog: serverLog, Handler: e.handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, BaseContext: func(net.Listener) context.Context { return serving }}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-serving.Done()
		shutdown, done := context.WithTimeout(context.Background(), shutdownTimeout)
		defer done()
		if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			events.emit(serverProblem, where{}, "The web server did not stop cleanly: "+err.Error(), fields{"err": err})
		}
	}()
	err = srv.Serve(listener)
	stopServing()
	<-stopped
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	e.shutdown("signal", err)
	if err != nil {
		return loggedError{err}
	}
	return nil
}

// started writes service.started. It comes after the lock, the log and the
// recovery, and before any work.
func (e *engine) started(address, message string) {
	events.emit(serviceStarted, where{}, message, fields{"version": version, "mode": e.mode, "address": address, "previous_stop": e.previous.Stop, "runs": len(e.runs)})
	e.noteMissingSettings()
	e.noteUncheckedOutputDir()
	e.noteModelURLCredential()
	noteRemoved(where{}, e.s.removed)
}

func (e *engine) noteModelURLCredential() {
	if warning := modelURLCredentialWarning(e.s); warning != "" {
		events.emit(settingsURLSecret, where{}, warning, fields{"settings": modelURLCredentialFields(e.s), "err": warning})
	}
}

// noteMissingSettings warns when there is no settings file. That is allowed,
// but it is also how an unmounted configuration folder looks.
func (e *engine) noteMissingSettings() {
	if err := e.s.missing; err != nil {
		events.emit(settingsFileMissing, where{}, "There is no settings file at "+e.s.file+", so the defaults are used", fields{"path": e.s.file, "err": err})
	}
}

// noteUncheckedOutputDir warns when harness.output_dir could not be checked. Its
// disk may come later, so the start goes on.
func (e *engine) noteUncheckedOutputDir() {
	if problem := e.s.outputProblem; problem != nil {
		events.emit(settingsOutputDir, where{}, "NightAgent started, but its output folder could not be checked. Until it is repaired, a new session that is told the folder fails, and one that goes on waits up to "+spelledTime(folderWaitLimit)+" for a disk that does not answer: "+problem.Error(), fields{"path": outputDir(e.s), "err": problem})
	}
}

// startFailed records an error that came before there was an engine. Without
// the lock the log has no files, so it goes to the journal only.
func startFailed(err error) error {
	events.close(serviceFailed, "NightAgent could not start: "+err.Error(), fields{"phase": "start", "err": err})
	return loggedError{err}
}

// loggedError is an error that the log already holds, so main does not print
// it a second time.
type loggedError struct{ error }

func (e loggedError) Unwrap() error { return e.error }

// serverLog takes what net/http writes about itself, such as a crash in a
// request with its stack, and makes one server.problem of each message.
var serverLog = log.New(serverProblems{}, "", 0)

type serverProblems struct{}

// serverNoise is what net/http writes differently for each repeat of the same
// crash in a request: the port of the client, the numbers of the goroutines
// and the values in the stack. The fold key of server.problem leaves it out.
var serverNoise = regexp.MustCompile(`(serving \S+):\d+|goroutine \d+|0x[0-9a-f]+`)

func (serverProblems) Write(b []byte) (int, error) {
	text := strings.TrimRight(string(b), "\n")
	first, _, _ := strings.Cut(text, "\n")
	events.emit(serverProblem, where{}, "The web server had an internal error: "+first, fields{"err": text})
	return len(b), nil
}

// remoteHost is the address of the browser without its port, which changes
// with every connection.
func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// failedRequest writes request.failed: the answer failed because of NightAgent
// or the share, not because of the request. A browser that went away is none.
func failedRequest(r *http.Request, status int, err error) {
	if r.Context().Err() != nil && errors.Is(err, r.Context().Err()) {
		return
	}
	events.emit(requestFailed, where{}, fmt.Sprintf("%s %s failed: %v", r.Method, r.URL.Path, err),
		fields{"method": r.Method, "path": r.URL.Path, "status": status, "err": err})
}

// answerWriter remembers the status of an answer for its record.
type answerWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *answerWriter) WriteHeader(status int) {
	if !w.wrote {
		w.status, w.wrote = status, true
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *answerWriter) Write(b []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(b)
}

// ReadFrom keeps the fast way of sending a file.
func (w *answerWriter) ReadFrom(source io.Reader) (int64, error) {
	w.wrote = true
	return io.Copy(w.ResponseWriter, source)
}

func (w *answerWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// runNow starts the inbox and waits for its run. If the service owns the share,
// it hands the start over to the service instead.
func runNow(ctx context.Context, s *settings) error {
	e, err := newEngine(s)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return askService(ctx, s)
	}
	if err != nil {
		return startFailed(err)
	}
	e.started("", "NightAgent "+version+" started for run-now, without the service")
	e.startLoop()
	e.mu.Lock()
	r, err := e.trigger("manual", time.Now())
	e.mu.Unlock()
	if err != nil {
		e.shutdown("finished", nil)
		return err
	}
	fmt.Println("Started", r.ID)
	err = e.await(ctx, r)
	switch {
	case ctx.Err() != nil:
		e.shutdown("signal", nil)
	case err != nil:
		e.shutdown("finished", err)
		return loggedError{err}
	default:
		e.shutdown("finished", nil)
		fmt.Println("Finished", r.ID)
	}
	return err
}

// await waits until the run and its reports are finished, the context ends, or
// the state of the runs cannot be saved.
func (e *engine) await(ctx context.Context, r *run) error {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			e.mu.Lock()
			finished := !r.Finished.IsZero()
			if _, reports := e.s.modelFor("report"); reports {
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
				return nil
			}
		}
	}
}

// askService hands a run-now to the service that owns the share.
func askService(ctx context.Context, s *settings) error {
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

// shutdown ends the engine: its loop, the workers and the schedules, then the
// log with one last record, then the lock. reason is signal or finished. With
// err the last record is service.failed instead of service.stopped. It also
// ends an engine whose loop never ran, and a second call does nothing.
func (e *engine) shutdown(reason string, err error) {
	e.ending.Do(func() {
		e.mu.Lock()
		looping := e.looping
		e.mu.Unlock()
		close(e.stop)
		if looping {
			<-e.done
		}
		e.mu.Lock()
		for _, cancel := range e.workers {
			cancel()
		}
		e.mu.Unlock()
		e.tasks.Wait()
		// After the last task, so that no call of a run is cut short: the
		// connections of the sources end here. A source that did not close
		// is named in the last record.
		closeErr := e.closeAllSources()
		if err != nil {
			phase := "running"
			if !looping {
				phase = "start"
			}
			cause := err
			if closeErr != nil {
				cause = errors.Join(err, closeErr)
			}
			events.close(serviceFailed, "NightAgent stopped because of an error: "+err.Error(), fields{"phase": phase, "err": cause})
		} else {
			events.close(serviceStopped, stoppedMessage(closeErr), fields{"mode": e.mode, "reason": reason, "uptime_s": int(time.Since(e.opened).Seconds())})
		}
		e.lock.Close()
	})
}
