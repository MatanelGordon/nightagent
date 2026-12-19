package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
	"unicode/utf8"
)

// The live view of a step log, as server-sent events.

func (e *engine) stream(w http.ResponseWriter, r *http.Request, id, name string) {
	e.mu.Lock()
	run := e.getRun(id)
	valid := run != nil && run.getStep(name) != nil
	root := e.s.folder("results")
	e.mu.Unlock()
	if !valid {
		http.NotFound(w, r)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		failedRequest(r, 500, errors.New("this connection cannot stream"))
		http.Error(w, "Streaming unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	path := filepath.Join(root, id, ".state", name+".log")
	offset := int64(0)
	fmt.Sscanf(r.Header.Get("Last-Event-ID"), "%d", &offset)
	if offset < 0 {
		offset = 0
	}
	if offset == 0 {
		offset = tailOffset(path, r.URL.Query().Get("tail"))
	}
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	heartbeat := time.NewTicker(12 * time.Second)
	defer heartbeat.Stop()
	reported := false // A view that cannot read the log says so once.
	for {
		b, err := readFrom(path, offset)
		if err != nil && !reported && !errors.Is(err, fs.ErrNotExist) { // A log that does not exist yet is normal.
			failedRequest(r, 200, err)
			reported = true
		}
		if b = wholeRunes(b); len(b) > 0 {
			offset += int64(len(b))
			data, _ := json.Marshal(string(b))
			if _, err := fmt.Fprintf(w, "id: %d\ndata: %s\n\n", offset, data); err != nil {
				return
			}
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-e.stop:
			return
		case <-tick.C:
		case <-heartbeat.C:
			fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		}
	}
}

// readFrom reads at most 64 KiB of a log from offset on.
func readFrom(path string, offset int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if _, err = file.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(file, 64<<10))
}

// tailOffset is where the last tail bytes of a log start, moved to the next
// line. Without a tail the log is read from the top.
func tailOffset(path, tail string) int64 {
	size, err := strconv.ParseInt(tail, 10, 64)
	if err != nil || size <= 0 {
		return 0
	}
	file, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() <= size {
		return 0
	}
	start := info.Size() - size
	line, _ := bufio.NewReader(io.NewSectionReader(file, start, size)).ReadSlice('\n')
	if len(line) == 0 || line[len(line)-1] != '\n' {
		return start
	}
	return start + int64(len(line))
}

// wholeRunes leaves out a character that is cut off at the end of b. The next read starts with it.
func wholeRunes(b []byte) []byte {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return b[:i]
			}
			break
		}
	}
	return b
}
