package main

import (
	"fmt"
	"regexp"
)

// sourceChainNames gives the chain of a prompt by its name, as a start reads
// it. A name that does not fit the pattern is a chain of its own. Every source
// that claims prompts one by one uses it, so that a chain is never split.
func sourceChainNames(s *settings) (func(string) string, error) {
	if s == nil {
		return func(name string) string { return "file " + name }, nil
	}
	pattern, err := regexp.Compile(s.str("chains", "pattern"))
	if err != nil {
		return nil, fmt.Errorf("chains.pattern: %w", err)
	}
	return func(name string) string {
		if item := parsePrompt(pattern, name, nil); !item.Ignored {
			return "chain " + item.Chain
		}
		return "file " + name
	}, nil
}
