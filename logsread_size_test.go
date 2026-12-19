package main

import (
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// How large a range is.

// TestLogSize says how much the night is: the bytes to read exact, the rows
// within 20 % of what the range then gives, and a session that was removed.
func TestLogSize(t *testing.T) {
	e, s := logReadTestNight(t)
	values, err := url.ParseQuery(logReadTestNightQuery)
	must(t, err)
	q, err := e.logsQuery(values, s, "range")
	must(t, err)
	_, rows, _ := logReadTestRange(t, e, q)
	bytes, counted := map[string]int64{}, map[string]int64{}
	for _, row := range rows {
		source := "app"
		if strings.HasPrefix(row.Ref, "s:") {
			source = row.Run + "/" + row.Step
		}
		bytes[source] += row.Bytes + 1
		counted[source]++
	}
	size, err := e.logSize(q)
	must(t, err)
	var total, all int64
	for _, source := range size.Sources {
		total += source.Bytes
		all += source.Rows
		want := bytes["app"]
		if source.Source != "app" {
			info, err := os.Stat(logReadStepLog(s.folder("results"), where{Run: strings.Split(source.Source, "/")[0], Step: strings.Split(source.Source, "/")[1]}))
			if err != nil || counted[source.Source] == 0 {
				if source.Bytes != 0 {
					t.Errorf("%s is not in the range and has %d bytes", source.Source, source.Bytes)
				}
				continue
			}
			want = info.Size()
			if source.Session != "kept" && source.Session != "cut" {
				t.Errorf("%s is %s", source.Source, source.Session)
			}
		}
		if source.Bytes != want || source.Rows < counted[source.Source]*8/10 || source.Rows > counted[source.Source]*12/10 {
			t.Errorf("%s: %d bytes and %d rows, the range read %d bytes and gave %d rows", source.Source, source.Bytes, source.Rows, want, counted[source.Source])
		}
	}
	if size.Bytes != total || size.Rows != all || len(size.Sources) < len(counted) {
		t.Errorf("the total %d bytes, %d rows of %d sources", size.Bytes, size.Rows, len(size.Sources))
	}
	t.Run("a step whose log was removed", func(t *testing.T) {
		r := e.getRun("2026-12-18_1700")
		p := r.getStep("01a-tests.md")
		p.Output = &outputState{State: "removed", KeepDays: 7}
		path := logReadStepLog(s.folder("results"), where{Run: r.ID, Step: p.Name})
		must(t, os.Remove(path))
		must(t, os.Remove(timesPath(path)))
		size, err := e.logSize(logQuery{From: q.From, To: q.To, Steps: []where{{Run: r.ID, Step: p.Name}}})
		must(t, err)
		want := logSize{Sources: []logSourceSize{{Source: r.ID + "/" + p.Name, Session: "removed"}}}
		if !reflect.DeepEqual(size, want) {
			t.Fatalf("size %+v", size)
		}
	})
}

// TestLogSizeEdges: a range without records of a file, a session that ended
// before the range or began after it, and one without times.
func TestLogSizeEdges(t *testing.T) {
	at := func(minutes int) time.Time { return logReadTestDay.Add(time.Duration(minutes) * time.Minute) }
	night := logReadTestRun("2026-12-18_1700", "01a-old.md", "02a-late.md", "03a-untimed.md")
	e, s := logReadTestEngine(t, night)
	logReadTestFile(t, s, at(0), logReadTestRecord(at(0), "run.started", where{}, "a", nil), logReadTestRecord(at(1), "run.started", where{}, "b", nil))
	logReadTestSession(t, s, where{Run: night.ID, Step: "01a-old.md"}, []string{"old"}, []int64{at(0).UnixMilli()}, at(0))
	logReadTestSession(t, s, where{Run: night.ID, Step: "02a-late.md"}, []string{"late"}, []int64{at(90).UnixMilli()}, time.Time{})
	logReadTestSession(t, s, where{Run: night.ID, Step: "03a-untimed.md"}, []string{"one", "two", "three"}, nil, time.Time{})
	size, err := e.logSize(logQuery{From: at(30), To: at(60), App: true, AllSteps: true})
	must(t, err)
	got := map[string]logSourceSize{}
	for _, source := range size.Sources {
		got[source.Source] = source
	}
	if got["app"].Bytes != 0 || got[night.ID+"/01a-old.md"].Bytes != 0 || got[night.ID+"/02a-late.md"].Bytes != 0 || got[night.ID+"/03a-untimed.md"].Rows != 3 || got[night.ID+"/03a-untimed.md"].Bytes != 14 {
		t.Fatalf("sizes %+v", got)
	}
	if _, rows, _ := logReadTestRange(t, e, logQuery{From: at(30), To: at(60), Steps: []where{{Run: night.ID, Step: "02a-late.md"}}}); len(rows) != 0 {
		t.Fatalf("a session after the range gave %v", rows)
	}
}
