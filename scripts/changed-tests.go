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
	names    []string
	refs     map[string]bool
	test     string
	event    bool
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
					identity = "method:" + receiverName(decl.Recv.List[0].Type) + "." + decl.Name.Name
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
			found = append(found, declaration{identity: identity, source: string(content[from:to]), names: names, refs: refs, test: test, event: refs["addEventCases"]})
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

func reachedTests(current []declaration, changed []int) []choice {
	users := map[string][]int{}
	var every []string
	for i, decl := range current {
		for name := range decl.refs {
			users[name] = append(users[name], i)
		}
		if strings.HasPrefix(decl.test, "TestEveryEvent") {
			every = append(every, decl.test)
		}
	}
	distance := map[int]int{}
	queue := append([]int(nil), changed...)
	for _, id := range changed {
		distance[id] = 0
	}
	tests := map[string]int{}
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
			if name == "_" {
				continue
			}
			for _, user := range users[name] {
				if old, ok := distance[user]; ok && old <= next {
					continue
				}
				distance[user] = next
				queue = append(queue, user)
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
	return choices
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
	selected := reachedTests(now, changedDeclarations(base, now))
	if len(selected) > testLimit {
		fmt.Fprintf(os.Stderr, "changed-tests: omitted %d reachable tests beyond the cap of %d; directly changed tests and shortest reference paths were kept\n", len(selected)-testLimit, testLimit)
		selected = selected[:testLimit]
	}
	for _, test := range selected {
		fmt.Println(test.name)
	}
}
