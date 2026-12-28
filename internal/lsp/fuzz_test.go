package lsp

import (
	"bufio"
	"bytes"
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
		_, _ = read(bufio.NewReader(bytes.NewBufferString(data)))
	})
}
