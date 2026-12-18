package main

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"
)

func timeRuleFor(t *testing.T, rule scheduleRule, zone string) timeRule {
	t.Helper()
	calculator, err := newTimeRule(rule, zone)
	if err != nil {
		t.Fatalf("%+v: %v", rule, err)
	}
	return calculator
}

func cronRule(expression string) scheduleRule {
	return scheduleRule{Type: "cron", Expression: expression}
}

func TestRecurringTimeExactInstants(t *testing.T) {
	daily := func(at string) scheduleRule { return scheduleRule{Type: "daily", At: at} }
	weekly := func(at string, days ...string) scheduleRule {
		return scheduleRule{Type: "weekly", At: at, Days: days}
	}
	for name, test := range map[string]struct {
		rule  scheduleRule
		zone  string
		after string
		want  string // Successive occurrences separated by spaces.
	}{
		"daily is strictly later":       {daily("09:00"), "UTC", "2026-12-18T09:00:00Z", "2026-12-19T09:00:00Z"},
		"daily a moment before":         {daily("09:00"), "UTC", "2026-12-18T08:59:59.999Z", "2026-12-18T09:00:00Z"},
		"daily midnight":                {daily("00:00"), "UTC", "2026-12-31T23:59:00Z", "2027-01-01T00:00:00Z"},
		"daily last minute":             {daily("23:59"), "UTC", "2026-12-31T23:59:00Z", "2027-01-01T23:59:00Z"},
		"weekly":                        {weekly("09:00", "Monday"), "Asia/Jerusalem", "2026-12-18T08:00:00Z", "2026-12-21T07:00:00Z 2026-12-28T07:00:00Z"},
		"weekly local date differs":     {weekly("01:00", "Sunday"), "Asia/Jerusalem", "2026-12-18T08:00:00Z", "2026-12-19T23:00:00Z"},
		"weekly several days":           {weekly("17:30", "Thursday", "Sunday", "Tuesday"), "UTC", "2026-12-18T08:00:00Z", "2026-12-20T17:30:00Z 2026-12-22T17:30:00Z 2026-12-24T17:30:00Z"},
		"cron office hours":             {cronRule("*/15 9-17 * * MON-FRI"), "UTC", "2026-12-18T17:30:00Z", "2026-12-18T17:45:00Z 2026-12-21T09:00:00Z"},
		"cron either day field":         {cronRule("0 9 1 * MON"), "UTC", "2026-11-30T09:00:00Z", "2026-12-01T09:00:00Z 2026-12-07T09:00:00Z"},
		"cron full weekday range":       {cronRule("0 9 1 * 0-7"), "UTC", "2026-12-18T00:00:00Z", "2027-01-01T09:00:00Z"},
		"cron leap day":                 {cronRule("0 9 29 2 *"), "UTC", "2026-12-18T00:00:00Z", "2028-02-29T09:00:00Z 2032-02-29T09:00:00Z"},
		"cron leap day across 2100":     {cronRule("0 9 29 2 *"), "UTC", "2096-02-29T09:00:00Z", "2104-02-29T09:00:00Z"},
		"cron Sunday as 7":              {cronRule("0 0 * * 7"), "UTC", "2026-12-18T00:00:00Z", "2026-12-20T00:00:00Z"},
		"cron list, range and step":     {cronRule("1,2,10-20/5 0 * * *"), "UTC", "2026-12-18T00:00:00Z", "2026-12-18T00:01:00Z 2026-12-18T00:02:00Z 2026-12-18T00:10:00Z 2026-12-18T00:15:00Z 2026-12-18T00:20:00Z"},
		"spring gap shifts":             {daily("02:30"), "America/New_York", "2026-03-08T00:00:00-05:00", "2026-03-08T07:00:00Z 2026-03-09T06:30:00Z"},
		"fall repeat runs once":         {daily("01:30"), "America/New_York", "2026-11-01T00:00:00-04:00", "2026-11-01T05:30:00Z 2026-11-02T06:30:00Z"},
		"fall second pass is skipped":   {daily("01:30"), "America/New_York", "2026-11-01T06:10:00Z", "2026-11-02T06:30:00Z"},
		"gap collapses several minutes": {cronRule("*/20 2,3 * * *"), "America/New_York", "2026-03-08T06:00:00Z", "2026-03-08T07:00:00Z 2026-03-08T07:20:00Z"},
		"half hour gap":                 {daily("02:15"), "Australia/Lord_Howe", "2026-10-03T12:00:00Z", "2026-10-03T15:30:00Z"},
		"gap that ends at midnight":     {daily("23:30"), "America/Nuuk", "2026-03-28T12:00:00Z", "2026-03-29T01:00:00Z"},
		"skipped midnight":              {daily("00:30"), "Africa/Cairo", "2026-04-23T12:00:00Z", "2026-04-23T22:00:00Z"},
		"skipped local date":            {daily("12:00"), "Pacific/Apia", "2011-12-29T23:00:00Z", "2011-12-30T22:00:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			rule := timeRuleFor(t, test.rule, test.zone)
			after := instant(t, test.after)
			for _, want := range strings.Fields(test.want) {
				got, err := rule.next(after)
				must(t, err)
				if got.Format(time.RFC3339Nano) != want {
					t.Fatalf("after %s got %s, want %s", after.Format(time.RFC3339), got.Format(time.RFC3339Nano), want)
				}
				after = got
			}
		})
	}
}

func TestRecurringTimeInterval(t *testing.T) {
	interval := func(every, anchor string) timeRule {
		return timeRuleFor(t, scheduleRule{Type: "interval", Every: every, Anchor: anchor}, "UTC")
	}
	for _, test := range []struct{ every, after, want string }{
		{"90m", "2026-12-18T07:00:00Z", "2026-12-18T08:00:00Z"},
		{"90m", "2026-12-18T08:00:00Z", "2026-12-18T09:30:00Z"},
		{"90m", "2026-12-18T08:10:00Z", "2026-12-18T09:30:00Z"},
		{"90m", "2026-12-18T10:04:00Z", "2026-12-18T11:00:00Z"},
		{"1s", "2026-12-18T08:00:00.500Z", "2026-12-18T08:00:01Z"},
		{"1d", "2028-02-28T08:00:00Z", "2028-02-29T08:00:00Z"},
		{"2w", "2026-12-18T08:00:01Z", "2027-01-01T08:00:00Z"},
		{"3650d", "2026-12-18T08:00:00Z", "2036-12-15T08:00:00Z"},
		{"1s", "2090-01-01T00:00:00Z", "2090-01-01T00:00:01Z"},
	} {
		got, err := interval(test.every, "2026-12-18T08:00:00Z").next(instant(t, test.after))
		must(t, err)
		if got.Format(time.RFC3339Nano) != test.want {
			t.Fatalf("every %s after %s got %s, want %s", test.every, test.after, got, test.want)
		}
	}
}

func TestRecurringTimeRejects(t *testing.T) {
	anchor := "2026-12-18T08:00:00Z"
	for _, rule := range []scheduleRule{
		{Type: "daily", At: "9:00"}, {Type: "daily", At: "24:00"}, {Type: "daily", At: "09:00:00"}, {Type: "daily", At: "09:00Z"}, {Type: "daily", At: "09:60"},
		{Type: "weekly", At: "09:00"}, {Type: "weekly", At: "09:00", Days: []string{}}, {Type: "weekly", At: "09:00", Days: []string{"Monday", "Monday"}}, {Type: "weekly", At: "09:00", Days: []string{"monday"}},
		{Type: "interval", Every: "0m", Anchor: anchor}, {Type: "interval", Every: "-5m", Anchor: anchor}, {Type: "interval", Every: "1.5h", Anchor: anchor}, {Type: "interval", Every: "1h30m", Anchor: anchor},
		{Type: "interval", Every: "1M", Anchor: anchor}, {Type: "interval", Every: "3651d", Anchor: anchor}, {Type: "interval", Every: "9999999999w", Anchor: anchor}, {Type: "interval", Every: "99999999999s", Anchor: anchor},
		{Type: "interval", Every: "5m", Anchor: "2026-12-18T08:00:00"},
		cronRule("* * * *"), cronRule("* * * * * *"), cronRule("@daily"), cronRule("60 * * * *"), cronRule("* 24 * * *"), cronRule("* * 0 * *"), cronRule("* * * 13 *"), cronRule("* * * * 8"),
		cronRule("*/0 * * * *"), cronRule("5/10 * * * *"), cronRule("1,,2 * * * *"), cronRule("20-10 * * * *"), cronRule("FRI-SUN * * * *"), cronRule("* * ? * *"), cronRule("* * L * *"), cronRule("* * * * 1#2"),
		cronRule("+5 * * * *"), cronRule("1.5 * * * *"), cronRule("* * * * *\n* * * * *"), cronRule("CRON_TZ=UTC * * * * *"), cronRule("*" + strings.Repeat(" ", maxCronBytes) + "* * * *"),
	} {
		if _, err := newTimeRule(rule, "UTC"); err == nil || len(err.Fields) != 1 {
			t.Fatalf("%+v was accepted or has no field: %v", rule, err)
		}
	}
	for _, expression := range []string{"0 9 31 2 *", "0 9 31 4,6,9,11 *"} {
		_, err := newTimeRule(cronRule(expression), "UTC")
		if err == nil || err.Code != "no_occurrence" {
			t.Fatalf("%s: %v", expression, err)
		}
	}
}

// TestRecurringTimeMatchesOracle compares random cron rules with a plain
// minute-by-minute search that knows nothing about dates or bit sets.
func TestRecurringTimeMatchesOracle(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	zones := []string{"UTC", "Asia/Kolkata", "America/St_Johns"}
	for i := 0; i < 60; i++ {
		minute, hour, weekday := random.Intn(60), random.Intn(24), random.Intn(7)
		rule := timeRuleFor(t, cronRule(fmt.Sprintf("%d,%d %d-23/3 * * %d", minute, (minute+7)%60, hour, weekday)), zones[i%len(zones)])
		location, err := time.LoadLocation(zones[i%len(zones)])
		must(t, err)
		// June and July have no clock changes in these zones.
		after := time.Date(2026, 6, 1+random.Intn(30), random.Intn(24), random.Intn(60), random.Intn(60), 0, time.UTC)
		want := after.Truncate(time.Minute)
		for matched := false; !matched; {
			want = want.Add(time.Minute)
			local := want.In(location)
			matched = int(local.Weekday()) == weekday && local.Hour() >= hour && (local.Hour()-hour)%3 == 0 && (local.Minute() == minute || local.Minute() == (minute+7)%60)
		}
		got, err := rule.next(after)
		must(t, err)
		if !got.Equal(want) {
			t.Fatalf("rule %d after %s got %s, want %s", i, after, got, want)
		}
	}
}
