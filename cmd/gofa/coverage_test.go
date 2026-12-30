package main

import "testing"

func TestBuildLogicalSourceMapInheritedLines(t *testing.T) {
	src := []byte(`//line /root/lib/lib.gofa:12:5
stmt
stmt
stmt
//line /root/lib/lib.gofa:4:9
stmt
stmt
`)
	m := buildLogicalSourceMap(src, func(name string) (string, bool) {
		if name == "/root/lib/lib.gofa" {
			return "lib/lib.gofa", true
		}
		return "", false
	})["lib/lib.gofa"]
	for _, logical := range []int{12, 13, 14} {
		pos, ok := m[logical]
		if !ok || pos.line != 12 || pos.file != "lib/lib.gofa" {
			t.Fatalf("logical line %d mapped to %+v, want explicit line 12", logical, pos)
		}
	}
	for _, logical := range []int{4, 5} {
		pos, ok := m[logical]
		if !ok || pos.line != 4 {
			t.Fatalf("logical line %d mapped to %+v, want explicit line 4", logical, pos)
		}
	}
}
