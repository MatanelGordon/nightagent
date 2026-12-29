package main

import (
	"embed"
	"fmt"
	"html/template"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// reportFonts supplements Inter, which is already embedded with the web app.
// Generated reports are single files and cannot fetch the site's other fonts.
//
//go:embed web/fonts/jetbrains-mono.woff2 web/fonts/space-grotesk.woff2
var reportFonts embed.FS

// humanDuration follows the same display rules as the web UI.
func humanDuration(d time.Duration) string {
	if d <= 0 {
		return "0 s"
	}
	if ms := d.Round(time.Millisecond).Milliseconds(); ms < 1000 {
		if ms == 0 {
			return "0 s"
		}
		return fmt.Sprintf("%d ms", ms)
	}
	secondsToTenths := math.Round(d.Seconds()*10) / 10
	if secondsToTenths < 10 {
		if secondsToTenths == math.Trunc(secondsToTenths) {
			return fmt.Sprintf("%.0f s", secondsToTenths)
		}
		return fmt.Sprintf("%.1f s", secondsToTenths)
	}
	seconds := int64(math.Round(d.Seconds()))
	if seconds < 60 {
		return fmt.Sprintf("%d s", seconds)
	}
	if seconds < 60*60 {
		minutes := seconds / 60
		if seconds %= 60; seconds == 0 {
			return fmt.Sprintf("%d m", minutes)
		}
		return fmt.Sprintf("%d m %d s", minutes, seconds)
	}
	minutes := int64(math.Round(d.Minutes()))
	hours := minutes / 60
	if minutes %= 60; minutes == 0 {
		return fmt.Sprintf("%d h", hours)
	}
	return fmt.Sprintf("%d h %02d m", hours, minutes)
}

func humanCost(usd float64) string {
	if usd == 0 {
		return "0"
	}
	places := 3 - int(math.Floor(math.Log10(math.Abs(usd))))
	scale := math.Pow10(places)
	if math.IsInf(scale, 0) || scale == 0 {
		return strconv.FormatFloat(usd, 'g', 4, 64)
	}
	rounded := math.Round(usd*scale) / scale
	label := strconv.FormatFloat(rounded, 'f', max(0, places), 64)
	if places > 0 {
		label = strings.TrimRight(strings.TrimRight(label, "0"), ".")
	}
	return label
}

func statusLabel(status string) string {
	if status == "waiting_for_budget" {
		return "usage-limit wait"
	}
	return strings.ReplaceAll(status, "_", " ")
}

func statusHeadline(status string) string {
	switch status {
	case "done":
		return "Step completed"
	case "failed":
		return "Step failed"
	case "canceled":
		return "Step canceled"
	case "waiting_for_budget":
		return "Usage-limit wait"
	case "not_started":
		return "Not started"
	case "moved":
		return "Went on in the queue"
	}
	label := statusLabel(status)
	if label == "" {
		return "Report"
	}
	return strings.ToUpper(label[:1]) + label[1:]
}

func reportTemplateFunctions() template.FuncMap {
	return template.FuncMap{"duration": humanDuration, "headline": statusHeadline, "label": statusLabel}
}

// parseReportTemplate supplies functions before parsing. Templates installed by
// older releases do not use them, but continue to parse and render unchanged.
func parseReportTemplate(path string) (*template.Template, error) {
	return template.New(filepath.Base(path)).Funcs(reportTemplateFunctions()).ParseFiles(path)
}
