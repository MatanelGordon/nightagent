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

type logsTestWriteBufferListener struct{ net.Listener }

func (l logsTestWriteBufferListener) Accept() (net.Conn, error) {
	connection, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if err := connection.(*net.TCPConn).SetWriteBuffer(32 << 10); err != nil {
		connection.Close()
		return nil, err
	}
	return connection, nil
}

func logsTestSmallWriteBufferServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.Listener = logsTestWriteBufferListener{server.Listener}
	server.Start()
	t.Cleanup(server.Close)
	return server
}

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

func logsTestThrough(t *testing.T, address, target string) {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second} // a raw part waits for a place
	response, err := client.Get("http://" + address + target)
	if err != nil {
		t.Fatalf("%s: %v, the places are held by clients that stopped reading", target, err)
	}
	must(t, response.Body.Close())
	if response.StatusCode == http.StatusTooManyRequests {
		t.Fatalf("%s: the places are still held by clients that stopped reading", target)
	}
}

func logsTestWaitPlaces(t *testing.T, events <-chan string, kind string, count int) {
	t.Helper()
	for count > 0 {
		select {
		case got := <-events:
			if got == kind {
				count--
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("timed out waiting for %s request places", kind)
		}
	}
}

func logsTestDrainPlaces(events <-chan string) {
	for {
		select {
		case <-events:
		default:
			return
		}
	}
}

func testLogsAPIStalled(t *testing.T, name string) {
	wait := logsWriteWait
	logsWriteWait = 300 * time.Millisecond
	t.Cleanup(func() { logsWriteWait = wait })
	taken, released := make(chan string, 16), make(chan string, 16)
	previousTaken, previousReleased := logsPlaceTaken, logsPlaceReleased
	logsPlaceTaken = func(kind string) { taken <- kind }
	logsPlaceReleased = func(kind string) { released <- kind }
	t.Cleanup(func() {
		logsPlaceTaken, logsPlaceReleased = previousTaken, previousReleased
	})
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
	record := logReadTestRecord(logReadTestDay, "run.started", where{Run: place.Run}, "record "+strings.Repeat("x", 8<<10), nil)
	logReadTestFile(t, s, logReadTestDay, strings.Repeat(record, 64)) // over the server's fixed 32 KiB write buffer
	logRawTestBig(t, s, place, 512<<10)
	t.Cleanup(logRawTestForget)
	server := logsTestSmallWriteBufferServer(t, e.handler())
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
	logsTestDrainPlaces(taken)
	logsTestDrainPlaces(released)
	logsTestStall(t, address, cases[name]...)
	kind := "long"
	if name == "raw" {
		kind = "raw"
	}
	logsTestWaitPlaces(t, taken, kind, logsSlots)
	logsTestWaitPlaces(t, released, "long", logsSlots)
	logsTestThrough(t, address, ranged+"&max_rows=1")
	logsTestThrough(t, address, "/api/logs/raw?view=line&offset=0&length=100&ref="+ref)
}

func TestLogsAPIStalled(t *testing.T)         { testLogsAPIStalled(t, "range") }
func TestLogsAPIStalledDownload(t *testing.T) { testLogsAPIStalled(t, "download") }
func TestLogsAPIStalledRaw(t *testing.T)      { testLogsAPIStalled(t, "raw") }

func TestLogsAPIStalledKeepAlive(t *testing.T) {
	wait := logsWriteWait
	logsWriteWait = 300 * time.Millisecond
	t.Cleanup(func() { logsWriteWait = wait })
	e, s := logReadTestEngine(t)
	logReadTestFile(t, s, logReadTestDay, logReadTestRecord(logReadTestDay, "run.started", where{}, "record", nil))
	server := httptest.NewServer(e.handler())
	t.Cleanup(server.Close)
	address := strings.TrimPrefix(server.URL, "http://")
	from := url.QueryEscape(logReadTestDay.Add(-time.Minute).Format(time.RFC3339))
	logsTestKeepAlive(t, address, "/api/logs/range?app=1&max_rows=1&from="+from)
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
		if closeErr := response.Body.Close(); err == nil {
			err = closeErr
		}
		if err != nil || response.StatusCode != 200 || !strings.Contains(string(body), `"end":true`) {
			t.Fatalf("answer %d on one connection: %d, %v, %.200s", i+1, response.StatusCode, err, body)
		}
		time.Sleep(3 * logsWriteWait)
	}
}
