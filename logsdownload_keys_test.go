package main

import (
	"strings"
	"testing"
	"time"
)

// A private key that a harness streams in parts, one line of JSON each, is
// hidden in the ZIP from its first part to its last, and what follows it is
// not.

// logDownloadTestShell is a line of Copilot's output as it streams.
func logDownloadTestShell(t *testing.T, sequence int, text string) string {
	return `{"type":"tool.shell_output","data":{"toolCallId":"call-1","stream":"stdout","text":` + logDigestTestJSON(t, text) + `,"sequence":` + string(rune('0'+sequence)) + `},"ephemeral":true}`
}

func TestLogDownloadZipKeyParts(t *testing.T) {
	const (
		body1 = "b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW"
		body2 = "QyNTUxOQAAACBhc2RmZ2hqa2xxd2VydHl1aW9wenhjdmJubTEyMzQ1Njc4OTA"
		body3 = "ZXJ0eXVpb3Bhc2RmZ2hqa2x6eGN2Ym5tcXdlcnR5dWlvcGFzZGZnaGprbHp4Y3Zi"
	)
	place := where{Run: "2026-12-18_1700", Step: "01a-keys.md"}
	night := &run{ID: place.Run, Started: logReadTestDay, Steps: []*step{{Name: place.Step, Status: "done", Attempts: 1}}}
	e, s := logReadTestEngine(t, night)
	lines := []string{
		"[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)",
		logDownloadTestShell(t, 0, "-----BEGIN OPENSSH PRIVATE KEY-----\n"+body1+"\n"),
		logDownloadTestShell(t, 1, body2+"\n"),
		logDownloadTestShell(t, 2, body3+"\n-----END OPENSSH PRIVATE KEY-----\nbuild ok\n"),
		logDownloadTestShell(t, 3, "tests passed\n"),
		"plain after the key",
	}
	var ms []int64
	for i := range lines {
		ms = append(ms, logReadTestDay.Add(time.Duration(i+1)*time.Second).UnixMilli())
	}
	logReadTestSession(t, s, place, lines, ms, time.Time{})
	session := logDownloadTestZip(t, logDownloadTestGet(t, e, logQuery{Run: place.Run}))[place.Run+"/sessions/"+place.Step+".log"]
	for _, secret := range []string{body1[:20], body2[:20], body3[:20]} {
		if strings.Contains(session, secret) {
			t.Errorf("the ZIP shows a part of the key, %s:\n%s", secret, session)
		}
	}
	for _, kept := range []string{"build ok", "tests passed", "plain after the key", `"toolCallId":"call-1"`} {
		if !strings.Contains(session, kept) {
			t.Errorf("the ZIP hides %q too:\n%s", kept, session)
		}
	}
}
