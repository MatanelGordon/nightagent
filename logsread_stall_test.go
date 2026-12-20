package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Clients that ask for a long answer and then stop reading cannot hold the
// four places, nor those of raw: a write waits at most logsWriteWait for its
// client, and the request then ends and gives its place back.

// logsTestStall sends each target from a client of its own that never reads
// the answer, and keeps the connections open until the test ends.
func logsTestStall(t *testing.T, address string, targets ...string) {
	t.Helper()
	for _, target := range targets {
		c, err := net.Dial("tcp", address)
		must(t, err)
		t.Cleanup(func() { c.Close() })
		if tcp, ok := c.(*net.TCPConn); ok {
			must(t, tcp.SetReadBuffer(4096))
		}
		_, err = fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: nightagent\r\n\r\n", target)
		must(t, err)
	}
}

// logsTestThrough asks for target until the answer is not 429, and fails when
// that takes longer than within.
func logsTestThrough(t *testing.T, address, target string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	client := &http.Client{Timeout: within} // a raw part waits for a place
	for {
		response, err := client.Get("http://" + address + target)
		if err != nil {
			t.Fatalf("%s: %v, the places are held by clients that stopped reading", target, err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusTooManyRequests {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: still 429 after %v, the places are held by clients that stopped reading", target, within)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestLogsAPIStalled(t *testing.T) {
	wait := logsWriteWait
	logsWriteWait = 300 * time.Millisecond
	t.Cleanup(func() { logsWriteWait = wait })
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
	var lines []string
	pad := strings.Repeat("x", 300)
	for i := 0; i < 60000; i++ {
		lines = append(lines, logReadTestRecord(logReadTestDay.Add(time.Duration(i)*time.Millisecond), "run.started", where{Run: place.Run}, "record "+pad, nil))
	}
	logReadTestFile(t, s, logReadTestDay, lines...)
	logRawTestBig(t, s, place, 24<<20)
	t.Cleanup(logRawTestForget)
	server := httptest.NewServer(e.handler())
	t.Cleanup(server.Close)
	address := strings.TrimPrefix(server.URL, "http://")
	from := url.QueryEscape(logReadTestDay.Add(-time.Minute).Format(time.RFC3339))
	ranged := "/api/logs/range?app=1&from=" + from
	ref := url.QueryEscape(logRef{Run: place.Run, Step: place.Step}.String())
	jsonl, text := "/api/logs/download?format=jsonl&app=1&from="+from, "/api/logs/download?format=text&app=1&from="+from
	line, full := "/api/logs/raw?view=line&download=1&ref="+ref, "/api/logs/raw?view=text&download=1&ref="+ref
	// A ZIP writes through the same writer as a download; its test data would
	// compress too well to fill the buffers.
	cases := map[string][]string{
		"range":    {ranged, ranged, ranged, ranged},
		"download": {jsonl, text, jsonl, text},
		"raw":      {line, full, line, full}, // the four places of raw too
	}
	t.Run("keep-alive", func(t *testing.T) { logsTestKeepAlive(t, address, ranged+"&max_rows=1") })
	for _, name := range []string{"range", "download", "raw"} {
		t.Run(name, func(t *testing.T) {
			logsTestStall(t, address, cases[name]...)
			time.Sleep(time.Second) // they are answered until their buffers are full
			logsTestThrough(t, address, ranged+"&max_rows=1", 10*time.Second)
			logsTestThrough(t, address, "/api/logs/raw?view=line&offset=0&length=100&ref="+ref, 10*time.Second)
		})
	}
}

// logsTestKeepAlive: the time to write is that of one answer. A browser that
// asks again on the same connection later gets its whole answer.
func logsTestKeepAlive(t *testing.T, address, target string) {
	c, err := net.Dial("tcp", address)
	must(t, err)
	defer c.Close()
	reader := bufio.NewReader(c)
	for i := 0; i < 2; i++ {
		_, err = fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: nightagent\r\n\r\n", target)
		must(t, err)
		response, err := http.ReadResponse(reader, nil)
		must(t, err)
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || response.StatusCode != 200 || !strings.Contains(string(body), `"end":true`) {
			t.Fatalf("answer %d on one connection: %d, %v, %.200s", i+1, response.StatusCode, err, body)
		}
		time.Sleep(3 * logsWriteWait)
	}
}
