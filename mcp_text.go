package main

import (
	"html"
	"regexp"
	"strings"
)

// A report is a page for people. For a session it becomes plain text with its
// headings and lists, without the style, the icons and the links of the page.

var (
	pageMain    = regexp.MustCompile(`(?is)<main\b[^>]*>(.*)</main>`)
	pageBody    = regexp.MustCompile(`(?is)<body\b[^>]*>(.*)</body>`)
	pageDropped = regexp.MustCompile(`(?is)<!--.*?-->|<style\b.*?</style>|<script\b.*?</script>|<svg\b.*?</svg>|<nav\b.*?</nav>|<footer\b.*?</footer>|<div class="(?:actions|legend)">.*?</div>`)
	pageHeading = regexp.MustCompile(`(?i)<h([1-6])\b[^>]*>`)
	pageItem    = regexp.MustCompile(`(?i)<li\b[^>]*>`)
	pageTerm    = regexp.MustCompile(`(?i)</dt>\s*<dd\b[^>]*>`)
	pageBreak   = regexp.MustCompile(`(?i)<br\b[^>]*>|</?(?:p|div|section|h[1-6]|ul|ol|dl|dt|dd|table|tr|pre|blockquote)\b[^>]*>|</li>`)
	pageTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	pageSpace   = regexp.MustCompile(`[ \t\r\f\v]+`)
	pageLines   = regexp.MustCompile(`\n{3,}`)
)

func pageText(page string) string {
	for _, part := range []*regexp.Regexp{pageMain, pageBody} {
		if found := part.FindStringSubmatch(page); found != nil {
			page = found[1]
			break
		}
	}
	page = pageDropped.ReplaceAllString(page, "")
	page = strings.ReplaceAll(page, "\n", " ")
	page = pageHeading.ReplaceAllString(page, "\n\n## ")
	page = pageItem.ReplaceAllString(page, "\n- ")
	page = pageTerm.ReplaceAllString(page, ": ")
	page = pageBreak.ReplaceAllString(page, "\n")
	page = html.UnescapeString(pageTag.ReplaceAllString(page, ""))
	lines := strings.Split(pageSpace.ReplaceAllString(page, " "), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(line)
	}
	text := pageLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
	// A heading inside a list item stays on the line of its dash.
	text = regexp.MustCompile(`(?m)^-\s*\n+## `).ReplaceAllString(text, "- ")
	return strings.TrimSpace(text)
}
