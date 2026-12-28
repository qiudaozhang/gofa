package compiler

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLanguageBehavior(t *testing.T) {
	const root = "testdata/behavior/"
	var cases []struct {
		Name, Since, Output, Code string
		Line, Column              int
	}
	if err := json.Unmarshal([]byte(readFixture(t, root+"cases.json")), &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 8 {
		t.Fatal("missing baseline cases")
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			name := tc.Name + ".gofa"
			src := readFixture(t, root+name+".txt")
			if tc.Since == "" || (tc.Code == "") == (tc.Output == "") {
				t.Fatal("invalid case metadata")
			}
			if tc.Code != "" {
				_, err := Compile(name, strings.NewReader(src))
				if err == nil {
					t.Fatal("missing diagnostic")
				}
				got := Locate(err)
				if got.Code != tc.Code || got.Line != tc.Line || got.Column != tc.Column || got.File != name {
					t.Fatalf("%s: %v", tc.Since, err)
				}
				return
			}
			bin := compileBinary(t, src)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin)
			cmd.Dir = filepath.Dir(bin)
			if out, err := cmd.CombinedOutput(); err != nil || string(out) != tc.Output {
				t.Fatalf("%s: got %q, want %q: %v", tc.Since, out, tc.Output, err)
			}
		})
	}
}
