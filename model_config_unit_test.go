package main

import "testing"

// The numbers of a model that count tokens say so beside the input (SE-03).
func TestModelFieldUnits(t *testing.T) {
	units := map[string]string{}
	for _, kind := range modelKinds {
		for _, field := range kind.Fields {
			units[field.Key] = field.Unit
		}
	}
	for _, key := range []string{"context_window", "reserved_output"} {
		if units[key] != "tokens" {
			t.Errorf("%s has the unit %q, want tokens", key, units[key])
		}
	}
}
