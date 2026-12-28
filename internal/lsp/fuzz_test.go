package lsp

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func FuzzReadFrame(f *testing.F) {
	for _, seed := range []string{
		"",
		"Content-Length: 0\r\n\r\n",
		"Content-Length: 2\r\n\r\n{}",
		"Content-Length: -1\r\n\r\n",
		"Content-Length: abc\r\n\r\n",
		"Content-Length: 2\n\n{}",
		"X: y\r\nContent-Length: 3\r\n\r\nabc",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data string) {
		if len(data) > 64<<10 {
			t.Skip()
		}
		body, err := read(bufio.NewReader(bytes.NewBufferString(data)))
		if err == nil && len(body) > len(data) {
			t.Fatal("invalid body length")
		}
	})
}

func TestFrameLimits(t *testing.T) {
	for _, data := range []string{
		strings.Repeat("x", maxHeaderBytes+1),
		strings.Repeat("X: a\r\n", maxHeaderBytes/5) + "Content-Length: 0\r\n\r\n",
		"Content-Length: 0\r\nContent-Length: 1\r\n\r\nx",
		"Content-Length: 33554432\r\n\r\n{}",
		"Content-Length: 33554433\r\n\r\n",
	} {
		if _, err := read(bufio.NewReaderSize(strings.NewReader(data), 32)); err == nil {
			t.Fatal("accepted invalid frame")
		}
	}
	frame := "X: " + strings.Repeat("x", 5000) + "\r\nContent-Length: 2\r\n\r\n{}"
	r := bufio.NewReaderSize(strings.NewReader(frame+frame), 32)
	for i := 0; i < 2; i++ {
		if body, err := read(r); err != nil || string(body) != "{}" {
			t.Fatalf("%q %v", body, err)
		}
	}
}
