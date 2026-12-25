package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"
)

// The Test buttons of Settings: the harness and the report model.

// testHarnessAPI runs the harness once, for the Test button.
func testHarnessAPI(w http.ResponseWriter, r *http.Request, s *settings) {
	start := time.Now()
	o := testHarness(r.Context(), s)
	name := harnessName(s)
	if o.err != nil {
		if r.Context().Err() == nil { // Not when the browser went away.
			failed := fields{"harness": name, "duration_ms": time.Since(start).Milliseconds(), "err": o.err}
			if o.started && o.code >= 0 {
				failed["exit_code"] = o.code
			}
			if lines := lastLines(o.hidden, events.scrubber()); len(lines) > 0 {
				failed["last_lines"] = lines
			}
			events.emit(harnessTestFailed, where{}, "The test of the harness "+name+" failed: "+o.err.Error(), failed)
		}
		err := o.err
		if o.started {
			err = fmt.Errorf("%w: %s", o.err, o.diagnostics)
		}
		apiError(w, 502, err)
		return
	}
	events.emit(harnessTestPassed, where{}, "The test of the harness "+name+" worked", fields{"harness": name, "duration_ms": time.Since(start).Milliseconds()})
	respond(w, map[string]any{"harness": name, "result": o.answer, "latency_ms": time.Since(start).Milliseconds()})
}

// testModelAPI asks the report model for a short answer, for the Test button.
func testModelAPI(w http.ResponseWriter, r *http.Request, s *settings) {
	start := time.Now()
	out, err := testModel(r.Context(), s)
	config, _ := s.modelFor("report")
	model := config.Model
	if err != nil {
		if r.Context().Err() == nil { // Not when the browser went away.
			failed := fields{"model": model, "duration_ms": time.Since(start).Milliseconds(), "err": err}
			var answer *modelError
			if errors.As(err, &answer) {
				failed["status"] = answer.Status
			}
			events.emit(modelTestFailed, where{}, "The test of the model "+model+" failed: "+err.Error(), failed)
		}
		apiError(w, 502, err)
		return
	}
	events.emit(modelTestPassed, where{}, "The test of the model "+model+" worked", fields{"model": model, "duration_ms": time.Since(start).Milliseconds()})
	respond(w, map[string]any{"result": out, "model": model, "latency_ms": time.Since(start).Milliseconds()})
}

// testHarness runs the harness once with a short prompt and returns all it did.
func testHarness(ctx context.Context, s *settings) outcome {
	args, err := commandArgs(s, prompt{Body: "Reply with exactly NIGHTAGENT_OK."}, "")
	if err != nil {
		return outcome{err: err, code: -1}
	}
	ctx, cancel := context.WithTimeout(ctx, min(s.duration("harness", "timeout"), 45*time.Second))
	defer cancel()
	return execute(ctx, args, s.path(s.str("harness", "workdir")), os.Environ(), func(string) {}, func(string) {})
}
func testModel(ctx context.Context, s *settings) (string, error) {
	config, ok := s.modelFor("report")
	if !ok {
		return "", errors.New("choose a model for Report generation in Settings › LLM models")
	}
	model := newModelClient(config)
	defer model.client.CloseIdleConnections()
	return model.ask(ctx, "test", "Reply with exactly NIGHTAGENT_OK.")
}
