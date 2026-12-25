// changed-tests prints root-package tests reached from declarations that
// differ from the merge base. References are followed by identifier through
// all root-package test files; the package is not type-checked.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const testLimit = 60

type declaration struct {
	identity string
	source   string
	file     string
	names    []string
	refs     map[string]bool
	writes   map[string]bool
	test     string
	event    bool
	blank    bool
	tagged   bool
}

func command(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

func revisionFiles(revision string) (map[string][]byte, error) {
	out, err := command("git", "ls-tree", "-r", "--name-only", revision)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, name := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if name == "" || strings.Contains(name, "/") || !strings.HasSuffix(name, "_test.go") {
			continue
		}
		content, err := command("git", "show", revision+":"+name)
		if err != nil {
			return nil, err
		}
		files[name] = content
	}
	return files, nil
}

func currentFiles() (map[string][]byte, error) {
	names, err := filepath.Glob("*_test.go")
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, name := range names {
		content, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		files[name] = content
	}
	return files, nil
}

func receiverName(expr ast.Expr) string {
	switch value := expr.(type) {
	case *ast.Ident:
		return value.Name
	case *ast.StarExpr:
		return "*" + receiverName(value.X)
	case *ast.IndexExpr:
		return receiverName(value.X)
	case *ast.IndexListExpr:
		return receiverName(value.X)
	case *ast.SelectorExpr:
		return receiverName(value.X) + "." + value.Sel.Name
	}
	return fmt.Sprintf("%T", expr)
}

func declaredNames(decl *ast.GenDecl) []string {
	var names []string
	for _, spec := range decl.Specs {
		switch value := spec.(type) {
		case *ast.ValueSpec:
			for _, name := range value.Names {
				names = append(names, name.Name)
			}
		case *ast.TypeSpec:
			names = append(names, value.Name.Name)
		}
	}
	return names
}

func isTest(name string) bool {
	if !strings.HasPrefix(name, "Test") || len(name) == len("Test") {
		return false
	}
	next, _ := utf8.DecodeRuneInString(name[len("Test"):])
	return !unicode.IsLower(next)
}

func buildTagged(content []byte) bool {
	before, _, _ := strings.Cut(string(content), "package ")
	return strings.Contains(before, "//go:build ")
}

func assignedNames(node ast.Node) map[string]bool {
	writes := map[string]bool{}
	ast.Inspect(node, func(child ast.Node) bool {
		var expressions []ast.Expr
		switch value := child.(type) {
		case *ast.AssignStmt:
			if value.Tok != token.DEFINE { // := declares a local variable
				expressions = value.Lhs
			}
		case *ast.IncDecStmt:
			expressions = []ast.Expr{value.X}
		}
		for _, expression := range expressions {
			if ident, ok := expression.(*ast.Ident); ok {
				writes[ident.Name] = true
			}
		}
		return true
	})
	return writes
}

func declarations(files map[string][]byte) ([]declaration, error) {
	var found []declaration
	for name, content := range files {
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, name, content, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		if file.Name.Name != "main" {
			continue
		}
		for _, node := range file.Decls {
			var names []string
			identity, test := "", ""
			start := node.Pos()
			switch decl := node.(type) {
			case *ast.FuncDecl:
				if decl.Body == nil {
					continue
				}
				names = []string{decl.Name.Name}
				identity = "func:" + decl.Name.Name
				if decl.Recv != nil {
					receiver := strings.TrimPrefix(receiverName(decl.Recv.List[0].Type), "*")
					identity = "method:" + receiver + "." + decl.Name.Name
					names = append(names, receiver)
				} else if isTest(decl.Name.Name) {
					test = decl.Name.Name
				}
				if decl.Doc != nil {
					start = decl.Doc.Pos()
				}
			case *ast.GenDecl:
				names = declaredNames(decl)
				if len(names) == 0 {
					continue
				}
				identity = decl.Tok.String() + ":" + strings.Join(names, ",")
				if decl.Doc != nil {
					start = decl.Doc.Pos()
				}
			default:
				continue
			}
			from, to := set.Position(start).Offset, set.Position(node.End()).Offset
			refs := map[string]bool{}
			ast.Inspect(node, func(child ast.Node) bool {
				if ident, ok := child.(*ast.Ident); ok {
					refs[ident.Name] = true
				}
				return true
			})
			blank := len(names) != 0
			for _, declared := range names {
				blank = blank && declared == "_"
			}
			found = append(found, declaration{
				identity: identity, source: string(content[from:to]), file: name,
				names: names, refs: refs, writes: assignedNames(node), test: test,
				event: refs["addEventCases"], blank: blank, tagged: buildTagged(content),
			})
		}
	}
	return found, nil
}

func changedDeclarations(base, current []declaration) []int {
	before := map[string]map[string]bool{}
	for _, decl := range base {
		if before[decl.identity] == nil {
			before[decl.identity] = map[string]bool{}
		}
		before[decl.identity][decl.source] = true
	}
	var changed []int
	for i, decl := range current {
		if !before[decl.identity][decl.source] {
			changed = append(changed, i)
		}
	}
	return changed
}

type choice struct {
	name     string
	distance int
}

func reachedFrom(current []declaration, start int, users, named map[string][]int, every []string) map[string]int {
	distance := map[int]int{start: 0}
	queue := []int{start}
	tests := map[string]int{}
	enqueue := func(name string, next int) {
		for _, user := range users[name] {
			if old, ok := distance[user]; ok && old <= next {
				continue
			}
			distance[user] = next
			queue = append(queue, user)
		}
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		decl, next := current[id], distance[id]+1
		if decl.test != "" {
			if old, ok := tests[decl.test]; !ok || distance[id] < old {
				tests[decl.test] = distance[id]
			}
		}
		if decl.event {
			for _, name := range every {
				if old, ok := tests[name]; !ok || next < old {
					tests[name] = next
				}
			}
		}
		for _, name := range decl.names {
			if name != "_" {
				enqueue(name, next)
			}
		}
		if decl.blank {
			for ref := range decl.refs {
				for _, definition := range named[ref] {
					for written := range current[definition].writes {
						enqueue(written, next)
					}
				}
			}
		}
	}
	return tests
}

// reachedFromInit returns the tests that use what an init function names, with
// their distance from it. Nothing calls an init function by its name.
func reachedFromInit(current []declaration, start int, users, named map[string][]int, every []string) map[string]int {
	tests := map[string]int{}
	follow := func(id int) {
		for test, hops := range reachedFrom(current, id, users, named, every) {
			if old, ok := tests[test]; !ok || hops+1 < old {
				tests[test] = hops + 1
			}
		}
	}
	for name := range current[start].refs {
		if name == "init" {
			continue
		}
		for _, id := range named[name] {
			follow(id)
		}
	}
	for name := range current[start].writes {
		if len(named[name]) != 0 {
			continue
		}
		// Only the product code declares this variable.
		for _, id := range users[name] {
			if id != start {
				follow(id)
			}
		}
	}
	return tests
}

func reachedTests(current []declaration, changed []int) ([]choice, error) {
	users := map[string][]int{}
	named := map[string][]int{}
	fileTests := map[string][]string{}
	var every []string
	for i, decl := range current {
		for name := range decl.refs {
			users[name] = append(users[name], i)
		}
		for _, name := range decl.names {
			if name != "_" {
				named[name] = append(named[name], i)
			}
		}
		if decl.test != "" {
			fileTests[decl.file] = append(fileTests[decl.file], decl.test)
		}
		if strings.HasPrefix(decl.test, "TestEveryEvent") {
			every = append(every, decl.test)
		}
	}
	tests := map[string]int{}
	for _, id := range changed {
		reached := reachedFrom(current, id, users, named, every)
		if len(reached) == 0 {
			decl := current[id]
			fallback := fileTests[decl.file]
			if len(fallback) == 0 && decl.identity == "func:init" {
				reached = reachedFromInit(current, id, users, named, every)
			}
			if len(fallback) == 0 && len(reached) == 0 {
				if decl.tagged {
					fmt.Fprintf(os.Stderr, "changed-tests: fallback for %s in %s: build-tagged variant has no top-level tests\n", decl.identity, decl.file)
					continue
				}
				return nil, fmt.Errorf("changed-tests: declaration %s in %s reaches no test and the file has no top-level tests", decl.identity, decl.file)
			}
			if len(fallback) == 0 {
				fmt.Fprintf(os.Stderr, "changed-tests: fallback for %s in %s: selecting the tests of the names in it\n", decl.identity, decl.file)
			} else {
				fmt.Fprintf(os.Stderr, "changed-tests: fallback for %s in %s: selecting every test in the file\n", decl.identity, decl.file)
			}
			for _, name := range fallback {
				reached[name] = 1
			}
		}
		for name, hops := range reached {
			if old, ok := tests[name]; !ok || hops < old {
				tests[name] = hops
			}
		}
	}
	choices := make([]choice, 0, len(tests))
	for name, hops := range tests {
		choices = append(choices, choice{name: name, distance: hops})
	}
	sort.Slice(choices, func(i, j int) bool {
		if choices[i].distance != choices[j].distance {
			return choices[i].distance < choices[j].distance
		}
		return choices[i].name < choices[j].name
	})
	return choices, nil
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: changed-tests.go <merge-base>")
		os.Exit(2)
	}
	baseFiles, err := revisionFiles(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	nowFiles, err := currentFiles()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	base, err := declarations(baseFiles)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	now, err := declarations(nowFiles)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	selected, err := reachedTests(now, changedDeclarations(base, now))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(selected) > testLimit {
		fmt.Fprintf(os.Stderr, "changed-tests: omitted %d reachable tests beyond the cap of %d; directly changed tests and shortest reference paths were kept\n", len(selected)-testLimit, testLimit)
		selected = selected[:testLimit]
	}
	for _, test := range selected {
		fmt.Println(test.name)
	}
}
