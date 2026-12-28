package lsp

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCancelInFlightGoQuery(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires shell fixture")
	}
	root := t.TempDir()
	file := filepath.Join(root, "main.gofa")
	if err := os.WriteFile(file, []byte("import \"strings\"\nfn main() { println(strings.TrimSpace(\"x\")) }"), 0600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "started")
	t.Setenv("GOFA_TEST_STARTED", marker)
	if err := os.WriteFile(filepath.Join(root, "go"), []byte("#!/bin/sh\n: > \"$GOFA_TEST_STARTED\"\nexec sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	in, w := io.Pipe()
	defer w.Close()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- Serve(in, &out) }()
	client := server{out: w}
	client.send(object{"id": 1, "method": "textDocument/hover", "params": object{"textDocument": object{"uri": uriOf(file)}, "position": position{1, 29}}})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("query did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	client.send(object{"method": "$/cancelRequest", "params": object{"id": 1}})
	client.send(object{"method": "textDocument/didOpen", "params": object{"textDocument": document{uriOf(file), "fn main() { missing() }", 2}}})
	w.Close()
	select {
	case err := <-done:
		if err != nil || !strings.Contains(out.String(), "-32800") || !strings.Contains(out.String(), "missing") {
			t.Fatalf("%v %s", err, out.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("request cancellation stalled")
	}
}
