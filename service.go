package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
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
		events.close(serviceFailed, "NightAgent could not start: "+err.Error(), fields{"phase": "start", "err": err})
		return err
	}
	e.mode = "serve"
	address := net.JoinHostPort(s.str("server", "bind"), strconv.Itoa(s.integer("server", "port")))
	listener, err := listen("tcp", address)
	if err != nil {
		e.shutdown("", err)
		return err
	}
	log.Printf("NightAgent %s listening on %s%s", version, listener.Addr(), s.str("server", "base_path"))
	// Only now, with the port open, does work begin.
	e.startLoop()
	if err = e.startRecurring(); err != nil { // The inbox must keep working.
		log.Printf("recurring prompts are unavailable: %v", err)
	}
	serving, stopServing := context.WithCancel(ctx)
	srv := &http.Server{Handler: e.handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, BaseContext: func(net.Listener) context.Context { return serving }}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-serving.Done()
		shutdown, done := context.WithTimeout(context.Background(), shutdownTimeout)
		defer done()
		srv.Shutdown(shutdown)
	}()
	err = srv.Serve(listener)
	stopServing()
	<-stopped
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	e.shutdown("signal", err)
	return err
}

// runNow starts the inbox and waits for its run. If the service owns the share,
// it hands the start over to the service instead.
func runNow(ctx context.Context, s *settings) error {
	e, err := newEngine(s)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return askService(ctx, s)
	}
	if err != nil {
		events.close(serviceFailed, "NightAgent could not start: "+err.Error(), fields{"phase": "start", "err": err})
		return err
	}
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
			if e.s.str("report", "url") != "" {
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
		if err != nil {
			phase := "running"
			if !looping {
				phase = "start"
			}
			events.close(serviceFailed, "NightAgent stopped because of an error: "+err.Error(), fields{"phase": phase, "err": err})
		} else {
			events.close(serviceStopped, "NightAgent stopped", fields{"mode": e.mode, "reason": reason, "uptime_s": int(time.Since(e.opened).Seconds())})
		}
		e.lock.Close()
	})
}
