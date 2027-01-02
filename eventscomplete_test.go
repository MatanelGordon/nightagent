package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// Nothing is missing: every event of the registry has a case that causes it,
// a place in the code that writes it, and its entry in docs/EVENTS.md, and
// nothing that the service runs writes around the registry. A later feature
// that adds an event fails here until it has all three (flow F12).

var updateEventDocs = flag.Bool("update", false, "write docs/EVENTS.md from the registry (make event-docs)")

const eventDocsPath = "docs/EVENTS.md"

// TestEventsCovered: every event of eventList has a case in TestEveryEvent, and
// no case is for an event that the registry does not know. The session.* rows
// are not in eventList: the reader of the Activity page makes them, not the log.
func TestEventsCovered(t *testing.T) {
	cased := map[string]bool{}
	variants := map[string]bool{}
	for _, c := range eventCases {
		if eventNamed(c.event) == nil {
			t.Errorf("a case of %s/%s is for an event that the registry does not know", c.event, c.variant)
		}
		if key := c.event + "/" + c.variant; variants[key] {
			t.Errorf("two cases are called %s", key)
		} else {
			variants[key] = true
		}
		cased[c.event] = true
	}
	for _, d := range eventList {
		if !d.Retired && !cased[d.Name] {
			t.Errorf("%s has no case: add one with addEventCases, as tests.md section 3 says", d.Name)
		}
	}
}

// TestEventsUsed: every event of the registry is written somewhere in the code
// that the service runs, found by go/parser. An event is held by a package
// variable, and is used where that variable is a value outside its definition.
func TestEventsUsed(t *testing.T) {
	files := parseProgram(t)
	held := map[string]string{} // event → its variable
	used := map[string]bool{}   // variable → used
	for _, file := range files {
		for name, event := range definedEvents(file.ast) {
			held[event] = name
		}
	}
	for _, file := range files {
		for name := range usedNames(file.ast) {
			used[name] = true
		}
	}
	for _, d := range eventList {
		name, ok := held[d.Name]
		switch {
		case !ok:
			t.Errorf("%s is not held by a package variable, so its use cannot be found", d.Name)
		case d.Retired && used[name]:
			t.Errorf("%s is retired but %s is still used", d.Name, name)
		case !d.Retired && !used[name]:
			t.Errorf("%s is never written: %s is used nowhere outside tests", d.Name, name)
		}
	}
}

// programFile is one Go file of the program, without its tests.
type programFile struct {
	name string
	ast  *ast.File
	set  *token.FileSet
}

func parseProgram(t *testing.T) []programFile {
	t.Helper()
	names, err := filepath.Glob("*.go")
	must(t, err)
	var files []programFile
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		set := token.NewFileSet()
		f, err := parser.ParseFile(set, name, nil, 0)
		must(t, err)
		files = append(files, programFile{name: name, ast: f, set: set})
	}
	if len(files) == 0 {
		t.Fatal("no Go files of the program")
	}
	return files
}

// definedEvents finds the package variables that hold an event:
// name = define(eventDef{Name: "area.word", …}).
func definedEvents(f *ast.File) map[string]string {
	found := map[string]string{}
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			value := spec.(*ast.ValueSpec)
			for i, name := range value.Names {
				if i < len(value.Values) {
					if event := definedName(value.Values[i]); event != "" {
						found[name.Name] = event
					}
				}
			}
		}
	}
	return found
}

// definedName is the event name of define(eventDef{Name: "…"}), or "".
func definedName(expr ast.Expr) string {
	call, ok := expr.(*ast.CallExpr)
	if !ok || !isIdent(call.Fun, "define") || len(call.Args) == 0 {
		return ""
	}
	literal, ok := call.Args[0].(*ast.CompositeLit)
	if !ok {
		return ""
	}
	for _, element := range literal.Elts {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok || !isIdent(pair.Key, "Name") {
			continue
		}
		if text, ok := pair.Value.(*ast.BasicLit); ok {
			name, _ := strconv.Unquote(text.Value)
			return name
		}
	}
	return ""
}

// usedNames are the identifiers of a file that are used as values: everything
// but the names that a declaration gives and the right side of _ = x.
func usedNames(f *ast.File) map[string]bool {
	declared := map[*ast.Ident]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ValueSpec:
			for i, name := range n.Names {
				declared[name] = true
				if name.Name == "_" && i < len(n.Values) {
					markBlankUses(n.Values[i], declared)
				}
			}
		case *ast.AssignStmt:
			for i, left := range n.Lhs {
				if isIdent(left, "_") && i < len(n.Rhs) {
					markBlankUses(n.Rhs[i], declared)
				}
			}
		}
		return true
	})
	used := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if ident, ok := n.(*ast.Ident); ok && !declared[ident] {
			used[ident.Name] = true
		}
		return true
	})
	return used
}

func markBlankUses(expr ast.Expr, marked map[*ast.Ident]bool) {
	if ident, ok := expr.(*ast.Ident); ok {
		marked[ident] = true
	}
}

// allowedOutput are the only places of the program, as "file function", that
// may write to standard output or standard error or use package log. They are
// commands that a person types in a terminal and that print their result
// there, and the journal itself. Everything the service does is a record.
var allowedOutput = map[string]string{
	"main.go main":                          "errors of a command",
	"main.go cli":                           "the usage text, version, and the answer of the script child",
	"main.go validateCommand":               "validate",
	"main.go warnOutputDir":                 "the warning about the output folder of doctor and validate",
	"main.go doctor":                        "doctor",
	"main.go doctorOutputNote":              "the line of doctor about the output note",
	"diagnostics.go diagnostics":            "diagnostics",
	"claudesetup.go runClaudeSetup":         "claude-setup",
	"claudeimport.go runClaudeImport":       "claude-import",
	"recurring_checks.go validateSchedules": "validate",
	"recurring_command.go listSchedules":    "schedule list",
	"recurring_command.go printSchedule":    "schedule add, enable and disable",
	"recurring_command.go switchSchedule":   "schedule enable and disable",
	"service.go runNow":                     "run-now prints the run that it started and finished",
	"service.go askService":                 "run-now prints that the service took the run",
	"service.go serverLog":                  "http.Server.ErrorLog, whose lines become server.problem",
	"eventlog.go events":                    "the journal itself",
	"eventlog_journal.go *":                 "the journal itself",
}

// secondLoggers are packages that no file may import, because they are a second log.
var secondLoggers = []string{"log/slog", "log/syslog"}

// TestNoOtherLogging: no file of the program writes to standard output or
// standard error, calls print or println, or uses package log, outside the
// places of allowedOutput.
func TestNoOtherLogging(t *testing.T) {
	for _, file := range parseProgram(t) {
		for _, problem := range otherLogging(file) {
			t.Error(problem)
		}
	}
}

// otherLogging lists the places of one file that write around the registry.
func otherLogging(file programFile) []string {
	logName := ""
	var problems []string
	for _, spec := range file.ast.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		for _, logger := range secondLoggers {
			if path == logger {
				problems = append(problems, fmt.Sprintf("%s imports %s, a second log", file.name, path))
			}
		}
		if path == "log" {
			logName = "log"
			if spec.Name != nil {
				logName = spec.Name.Name
			}
		}
	}
	for _, decl := range file.ast.Decls {
		for _, p := range declaredPlaces(decl) {
			if allowedPlace(file.name, p.name) {
				continue
			}
			ast.Inspect(p.node, func(n ast.Node) bool {
				if what := terminalOutput(n, logName); what != "" {
					problems = append(problems, fmt.Sprintf("%s: %s in %s writes around the registry; write a record with events.emit instead", file.set.Position(n.Pos()), what, p.name))
				}
				return true
			})
		}
	}
	return problems
}

// codePlace is a function or a package variable, with what belongs to it.
type codePlace struct {
	name string
	node ast.Node
}

func declaredPlaces(decl ast.Decl) []codePlace {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		return []codePlace{{d.Name.Name, d}}
	case *ast.GenDecl:
		var places []codePlace
		for _, spec := range d.Specs {
			switch s := spec.(type) {
			case *ast.ValueSpec:
				for _, name := range s.Names {
					places = append(places, codePlace{name.Name, s})
				}
			case *ast.TypeSpec:
				places = append(places, codePlace{s.Name.Name, s})
			}
		}
		return places
	}
	return nil
}

func allowedPlace(file, name string) bool {
	_, whole := allowedOutput[file+" *"]
	_, one := allowedOutput[file+" "+name]
	return whole || one
}

// terminalOutput names what a node writes to the terminal, or "".
func terminalOutput(n ast.Node, logName string) string {
	switch n := n.(type) {
	case *ast.SelectorExpr:
		pkg, ok := n.X.(*ast.Ident)
		if !ok {
			return ""
		}
		switch {
		case pkg.Name == "os" && (n.Sel.Name == "Stdout" || n.Sel.Name == "Stderr"):
			return "os." + n.Sel.Name
		case pkg.Name == "fmt" && strings.HasPrefix(n.Sel.Name, "Print"):
			return "fmt." + n.Sel.Name
		case logName != "" && pkg.Name == logName:
			return "package log (" + logName + "." + n.Sel.Name + ")"
		}
	case *ast.CallExpr:
		if isIdent(n.Fun, "print") || isIdent(n.Fun, "println") {
			return n.Fun.(*ast.Ident).Name
		}
	}
	return ""
}

// The way to write docs/EVENTS.md again, also in an extracted release, which has no Make.
const eventDocsHint = "run make event-docs, or in a release sh ./dev.sh go test -run '^TestEventDocs$' . -args -update"

// TestEventDocs: docs/EVENTS.md is what the registry says. make event-docs
// writes it again; it is never edited by hand.
func TestEventDocs(t *testing.T) {
	want := eventDocs()
	if *updateEventDocs {
		must(t, os.WriteFile(eventDocsPath, []byte(want), 0644))
		return
	}
	b, err := os.ReadFile(eventDocsPath)
	if err != nil {
		t.Fatalf("%v: %s", err, eventDocsHint)
	}
	if got := string(b); got != want {
		t.Fatalf("%s is not what the registry says, at line %d: %s\n got: %s\nwant: %s", eventDocsPath, docsDifference(got, want)+1, eventDocsHint, docsLine(got, docsDifference(got, want)), docsLine(want, docsDifference(got, want)))
	}
}

func docsDifference(a, b string) int {
	left, right := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range left {
		if i >= len(right) || left[i] != right[i] {
			return i
		}
	}
	return len(left)
}

func docsLine(text string, n int) string {
	lines := strings.Split(text, "\n")
	if n >= len(lines) {
		return "(the end)"
	}
	return lines[n]
}

// eventSections give the areas of the registry their heading, in this order.
// An area that none names gets a section of its own after them.
var eventSections = []struct{ title, areas string }{
	{"Service and web server", "service server request login settings"},
	{"Runs", "run"},
	{"Steps", "step"},
	{"Worktrees and Git", "worktree git"},
	{"Prompts", "prompt"},
	{"Queue", "queue"},
	{"Projects", "project"},
	{"History", "history"},
	{"Reports, the model and the tests", "report model harness"},
	{"The chat of the Activity page", "chat"},
	{"Schedules", "schedule"},
	{"MCP and hooks", "mcp hook"},
	{"The log itself", "log"},
}

const sessionSection = "Rows of a step's session"

// eventDocs is docs/EVENTS.md as the registry says it.
func eventDocs() string {
	var b strings.Builder
	b.WriteString(`# Events

<!-- Written by make event-docs from events.go and eventslogs.go. Do not edit by hand. -->

Every record in NightAgent's log files names one of the events below. [LOGS.md](LOGS.md) says where the files are and how to read them.

- A record has ` + "`time`, `level`, `event`, `message` and `src`" + `, and ` + "`run`, `step` and `schedule`" + ` when they apply. The fields below are under ` + "`data`" + `.
- Every ` + "`warn` and `error`" + ` has ` + "`err`" + `, the full error text, and a hint: what to do.
- An *optional* field is left out when it does not apply.
- An event that *folds* is written once. The same record again within ten minutes is counted, and after ten minutes, or when NightAgent stops, one more record follows with ` + "`repeats`, `since` and `until`" + `.
- Names of fields end in their unit: ` + "`_ms`, `_s`, `_at` (a time in UTC), `_bytes`" + `. Others are counts, names or words.
- ` + "`debug`" + ` events are written only when ` + "`logs.level`" + ` is ` + "`debug`" + `. ` + "`service.*`" + ` events are written at every level.

`)
	titles, sections := eventsBySection()
	var contents []string
	for _, title := range append(titles, sessionSection, "Adding an event") {
		contents = append(contents, fmt.Sprintf("[%s](#%s)", title, docsAnchor(title)))
	}
	fmt.Fprintf(&b, "%d events: %s\n", len(eventList), strings.Join(contents, " · "))
	for _, title := range titles {
		fmt.Fprintf(&b, "\n## %s\n", title)
		for _, d := range sections[title] {
			writeEventDoc(&b, d)
		}
	}
	fmt.Fprintf(&b, "\n## %s\n\nThe Activity page makes these rows from the lines of a step's session. They are never written to the log files, so they have no `err` and no hint.\n", sessionSection)
	for _, d := range sessionEvents {
		writeEventDoc(&b, d)
	}
	b.WriteString(eventRules)
	return b.String()
}

// eventRules are the rules for a later feature that adds events, section 11 of
// the plan's events.md.
const eventRules = `
## Adding an event

A feature that logs adds its events to ` + "`events.go`" + ` and follows these rules. The tests check what they can.

1. The word before the dot is an area of the product, from ` + "`eventAreas`" + `. The word after it says what happened, in the past: ` + "`started`, `done`, `failed`, `skipped`, `changed`" + `.
2. One event has one level and one meaning. Something that can pass or fail is two events.
3. Every ` + "`warn` and `error`" + ` has ` + "`err`" + ` and a hint that a person can act on, or that says there is nothing to do.
4. A feature that runs by itself has at least: triggered, finished with counts and duration, each way to fail, and skipped with the reason. Then "why did nothing happen?" has an answer.
5. Something that is normal for some operators is ` + "`info`" + `. At most a few ` + "`info`" + ` records per run, step or schedule date; more is ` + "`debug`" + `.
6. Never rename an event or change its meaning, because queries use the names. Add a new one and mark the old one ` + "`Retired`" + `.
7. A test causes it with ` + "`addEventCases`" + `, the code writes it with ` + "`events.emit`" + `, and ` + "`make event-docs`" + ` writes this page again. ` + "`make test`" + ` fails until all three are there.
`

// eventsBySection puts every event of the registry under the heading of its
// area, and gives the headings that have events, in order.
func eventsBySection() ([]string, map[string][]*eventDef) {
	sections := map[string][]*eventDef{}
	var others []string
	for _, d := range eventList {
		area, _, _ := strings.Cut(d.Name, ".")
		title := area
		for _, section := range eventSections {
			if slices.Contains(strings.Fields(section.areas), area) {
				title = section.title
			}
		}
		if sections[title] == nil && title == area {
			others = append(others, title)
		}
		sections[title] = append(sections[title], d)
	}
	var titles []string
	for _, section := range eventSections {
		if sections[section.title] != nil {
			titles = append(titles, section.title)
		}
	}
	return append(titles, others...), sections
}

// docsAnchor is the anchor that GitHub gives a heading.
func docsAnchor(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

func writeEventDoc(b *strings.Builder, d *eventDef) {
	fmt.Fprintf(b, "\n### `%s`\n\n**%s**", d.Name, d.Level)
	if d.Folds {
		b.WriteString(", folds")
	}
	if d.Retired {
		b.WriteString(", retired: no longer written, kept so that older files can be read")
	}
	fmt.Fprintf(b, ". %s\n", docsSentence(d.Meaning))
	if d.Folds {
		causes := []string{"`run`", "`step`", "`schedule`", "`err`"}
		for _, f := range d.Fields {
			if f.Cause {
				causes = append(causes, "`"+f.Name+"`")
			}
		}
		last := len(causes) - 1
		fmt.Fprintf(b, "\nRepeats fold when %s and %s are the same.\n", strings.Join(causes[:last], ", "), causes[last])
	}
	if d.Hint != "" {
		fmt.Fprintf(b, "\nWhat to do: %s\n", d.Hint)
	}
	if len(d.Hints) > 0 {
		keys := make([]string, 0, len(d.Hints))
		for key := range d.Hints {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		b.WriteString("\nWhat to do:\n\n")
		for _, key := range keys {
			name, value, _ := strings.Cut(key, "=")
			fmt.Fprintf(b, "- when `%s` is `%s`: %s\n", name, value, d.Hints[key])
		}
	}
	if len(d.Fields) > 0 {
		b.WriteString("\n| Field | Meaning |\n|---|---|\n")
		for _, f := range d.Fields {
			name := "`" + f.Name + "`"
			if f.Optional {
				name += " (optional)"
			}
			fmt.Fprintf(b, "| %s | %s |\n", name, strings.ReplaceAll(docsSentence(f.Meaning), "|", "\\|"))
		}
	}
}

// sentence ends a text with a full stop.
func docsSentence(text string) string {
	if strings.HasSuffix(text, ".") || strings.HasSuffix(text, "?") || strings.HasSuffix(text, "\"") {
		return text
	}
	return text + "."
}
