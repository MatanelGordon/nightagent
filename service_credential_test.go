package main

import "testing"

func TestNoteModelURLCredential(t *testing.T) {
	got := captureEvents(t)
	s := testSettings(t, func(c config) {
		c["report"]["url"] = "http://url-user-value-4026@model.example"
	})

	idleEngine(t, s).noteModelURLCredential()

	warnings := got.named("settings.url_secret")
	if len(warnings) != 1 || !is(warnings[0], "settings", []string{"report.url"}) {
		t.Fatalf("URL credential warning: %+v", warnings)
	}
}
