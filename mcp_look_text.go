package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"
)

// The texts that night_look reads: prompts, answers and reports, a part at a time.

// lookPrompt reads the text of a prompt that is queued, waits, or ran.
func (e *engine) lookPrompt(ctx context.Context, args lookArgs) (any, error) {
	origins := 0
	for _, given := range []bool{args.Entry != "", args.File != "", args.Run != ""} {
		if given {
			origins++
		}
	}
	if origins != 1 || args.Source != "" && args.File == "" || args.Step != "" && args.Run == "" {
		return nil, badArgument("Say which prompt: run and step, or entry, or source and file.")
	}
	raw, name, err := e.promptText(ctx, args)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(raw) {
		return nil, toolFail("not_text", "", "%s is not UTF-8 text.", name)
	}
	return textPage(map[string]any{"prompt": name}, string(raw), args), nil
}

func (e *engine) promptText(ctx context.Context, args lookArgs) (raw []byte, name string, err error) {
	switch {
	case args.Entry != "":
		e.mu.Lock()
		entry, found := queueFind(e.queue, args.Entry)
		s := e.s
		e.mu.Unlock()
		if !found {
			return nil, "", toolFail("not_found", "Call night_look what=queue.", "The chain has no entry %q.", args.Entry)
		}
		raw, _, err = readQueueAPIPrompt(s, entry)
		return raw, entry.Name, err
	case args.File != "":
		if err = queueNameError(args.File); err != nil {
			return nil, "", err
		}
		_, src, err := e.waitingSource(args.Source)
		if err != nil {
			return nil, "", queueSourceError(err)
		}
		raw, _, err = readSourceWaiting(ctx, src, args.File)
		if err != nil {
			return nil, "", queueSourceError(err)
		}
		return raw, args.File, nil
	}
	e.mu.Lock()
	r, p, err := e.lookedUpStep(args.Run, args.Step)
	if err != nil {
		e.mu.Unlock()
		return nil, "", err
	}
	id, step, s := r.ID, p.Name, e.s
	e.mu.Unlock()
	raw, _, err = historyCopy(s, id, step, maxRequestBytes)
	return raw, step, err
}

// lookText reads the answer or the report of a step.
func (e *engine) lookText(args lookArgs) (any, error) {
	e.mu.Lock()
	r, p, err := e.lookedUpStep(args.Run, args.Step)
	if err != nil {
		e.mu.Unlock()
		return nil, err
	}
	id, name, state, report, s := r.ID, p.Name, stepState(p.Status), p.Report, e.s
	e.mu.Unlock()
	folder, extension := "results", ".md"
	if args.What == "report" {
		folder, extension = "responses", ".html"
	}
	path, err := regularFile(s.folder(folder), id, outputName(name, extension))
	var raw []byte
	if err == nil {
		raw, err = os.ReadFile(path)
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errRefused) {
		if args.What == "report" {
			return nil, toolFail("no_report", "Wait for it with night_wait events=[report_ready], or read what=answer.", "Step %s has no report now (step: %s, report: %s).", name, state, orNone(report))
		}
		return nil, toolFail("no_answer", "Look at what=step for its state.", "Step %s has no answer (state: %s).", name, state)
	}
	if err != nil {
		return nil, err
	}
	text := string(raw)
	if args.What == "report" {
		text = pageText(text)
	}
	return textPage(map[string]any{"run": id, "step": name, "state": state}, text, args), nil
}

func orNone(text string) string {
	if text == "" {
		return "none"
	}
	return text
}

// textPage adds a part of a text to a view. Secrets are hidden in the whole
// text first, or the cut could split one.
func textPage(view map[string]any, text string, args lookArgs) map[string]any {
	runes := []rune(events.scrubber().text(strings.ToValidUTF8(text, "\uFFFD")))
	from := min(args.Offset, len(runes))
	to := min(from+args.MaxChars, len(runes))
	view["text"], view["chars"] = string(runes[from:to]), len(runes)
	if to < len(runes) {
		view["next_offset"] = to
	}
	return view
}
