// changed-tests prints root-package tests whose body, doc comment, or directly
// called same-file helper differs from the merge base.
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

type function struct {
	name   string
	file   string
	source string
	decl   *ast.FuncDecl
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

func functions(files map[string][]byte) (map[string]function, error) {
	found := map[string]function{}
	for name, content := range files {
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, name, content, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		if file.Name.Name != "main" {
			continue
		}
		for _, declaration := range file.Decls {
			decl, ok := declaration.(*ast.FuncDecl)
			if !ok || decl.Recv != nil || decl.Body == nil {
				continue
			}
			start := decl.Pos()
			if decl.Doc != nil {
				start = decl.Doc.Pos()
			}
			from := set.Position(start).Offset
			to := set.Position(decl.Body.End()).Offset
			found[decl.Name.Name] = function{name: decl.Name.Name, file: name, source: string(content[from:to]), decl: decl}
		}
	}
	return found, nil
}

func isTest(name string) bool {
	if !strings.HasPrefix(name, "Test") || len(name) == len("Test") {
		return false
	}
	next, _ := utf8.DecodeRuneInString(name[len("Test"):])
	return !unicode.IsLower(next)
}

func calls(body *ast.BlockStmt, name string) bool {
	called := false
	ast.Inspect(body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		ident, ok := call.Fun.(*ast.Ident)
		if ok && ident.Name == name {
			called = true
		}
		return !called
	})
	return called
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
	base, err := functions(baseFiles)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	now, err := functions(nowFiles)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	changedHelpers := map[string]bool{}
	for name, current := range now {
		before, existed := base[name]
		if !isTest(name) && (!existed || current.source != before.source) {
			changedHelpers[name] = true
		}
	}
	changed := map[string]bool{}
	for name, current := range now {
		if !isTest(name) {
			continue
		}
		before, existed := base[name]
		if !existed || current.source != before.source {
			changed[name] = true
			continue
		}
		for helper := range changedHelpers {
			if now[helper].file == current.file && calls(current.decl.Body, helper) {
				changed[name] = true
				break
			}
		}
	}
	var names []string
	for name := range changed {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Println(name)
	}
}
