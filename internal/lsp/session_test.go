package lsp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

// protocolSession drives a real Serve loop over pipes so tests exercise JSON
// framing, notifications, request ids and cancellation like an editor client.
type protocolSession struct {
	t         *testing.T
	in        io.WriteCloser
	mu        sync.Mutex
	nextID    int
	pending   map[int]chan map[string]any
	diags     []publishedDiagnostic
	diagReady chan struct{}
	done      chan error
	closed    bool
}

func newProtocolSession(t *testing.T) *protocolSession {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := Serve(inR, outW)
		_ = outW.Close()
		done <- err
	}()
	s := &protocolSession{
		t: t, in: inW, pending: map[int]chan map[string]any{},
		diagReady: make(chan struct{}, 1), done: done,
	}
	go s.readLoop(outR)
	t.Cleanup(func() {
		s.mu.Lock()
		already := s.closed
		s.closed = true
		s.mu.Unlock()
		if already {
			return
		}
		_ = inW.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Errorf("LSP server did not exit")
		}
	})
	return s
}

func (s *protocolSession) readLoop(r io.Reader) {
	br := bufio.NewReader(r)
	for {
		body, err := read(br)
		if err != nil {
			return
		}
		var header struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(body, &header); err != nil {
			return
		}
		if header.Method == "textDocument/publishDiagnostics" {
			var d publishedDiagnostic
			if json.Unmarshal(header.Params, &d) == nil {
				d.Raw = header.Params
				s.mu.Lock()
				s.diags = append(s.diags, d)
				s.mu.Unlock()
				select {
				case s.diagReady <- struct{}{}:
				default:
				}
			}
			continue
		}
		if header.ID == nil {
			continue
		}
		var resp map[string]any
		_ = json.Unmarshal(body, &resp)
		s.mu.Lock()
		ch := s.pending[*header.ID]
		delete(s.pending, *header.ID)
		s.mu.Unlock()
		if ch != nil {
			ch <- resp
		}
	}
}

func (s *protocolSession) write(msg map[string]any) {
	s.t.Helper()
	msg["jsonrpc"] = "2.0"
	body, err := json.Marshal(msg)
	if err != nil {
		s.t.Fatal(err)
	}
	s.mu.Lock()
	_, err = fmt.Fprintf(s.in, "Content-Length: %d\r\n\r\n%s", len(body), body)
	s.mu.Unlock()
	if err != nil {
		s.t.Fatalf("write LSP message: %v", err)
	}
}

func (s *protocolSession) sendRequest(method string, params any) (int, <-chan map[string]any) {
	s.t.Helper()
	s.mu.Lock()
	s.nextID++
	id := s.nextID
	ch := make(chan map[string]any, 1)
	s.pending[id] = ch
	s.mu.Unlock()
	s.write(map[string]any{"id": id, "method": method, "params": params})
	return id, ch
}

func (s *protocolSession) request(method string, params any) map[string]any {
	s.t.Helper()
	_, ch := s.sendRequest(method, params)
	return s.await(ch)
}

func (s *protocolSession) await(ch <-chan map[string]any) map[string]any {
	s.t.Helper()
	select {
	case resp := <-ch:
		return resp
	case <-time.After(15 * time.Second):
		s.t.Fatalf("timed out waiting for LSP response")
		return nil
	}
}

func (s *protocolSession) notify(method string, params any) {
	s.t.Helper()
	s.write(map[string]any{"method": method, "params": params})
}

func (s *protocolSession) diagnostics() []publishedDiagnostic {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]publishedDiagnostic, len(s.diags))
	copy(out, s.diags)
	return out
}

func (s *protocolSession) waitDiagnostic(uri string, version int) publishedDiagnostic {
	s.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		for _, d := range s.diagnostics() {
			if d.URI == uri && d.Version == version {
				return d
			}
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("timed out waiting for diagnostics %s v%d; got %s", uri, version, summarizeDiagnostics(s.diagnostics()))
		}
		select {
		case <-s.diagReady:
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (s *protocolSession) diagnosticCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.diags)
}

func (s *protocolSession) waitNewDiagnostic(uri string, from int, match func(publishedDiagnostic) bool) publishedDiagnostic {
	s.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		for _, d := range s.diagnostics()[min(from, s.diagnosticCount()):] {
			if d.URI == uri && match(d) {
				return d
			}
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("timed out waiting for new diagnostics from %s; got %s", uri, summarizeDiagnostics(s.diagnostics()))
		}
		select {
		case <-s.diagReady:
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func summarizeDiagnostics(list []publishedDiagnostic) string {
	var parts []string
	for _, d := range list {
		parts = append(parts, fmt.Sprintf("v%d=%s", d.Version, string(d.Raw)))
	}
	return strings.Join(parts, " ")
}

func responseErrorCode(resp map[string]any) int {
	errObj, ok := resp["error"].(map[string]any)
	if !ok {
		return 0
	}
	code, _ := errObj["code"].(float64)
	return int(code)
}
