// Package dap implements Gofa's Debug Adapter Protocol bridge. It prepares a
// mapped Go build of a Gofa package, builds a debug binary and proxies DAP to
// Delve's headless DAP server. Delve consumes the //line directives in the
// mapped source, so breakpoints and stack frames refer to .gofa files.
package dap

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"gofa/internal/compiler"
)

const maxFrameSize = 32 << 20

type Options struct {
	// Dlv is the delve executable; empty uses GOFA_DLV or "dlv" on PATH.
	Dlv string
	// Log receives adapter/backend diagnostics when non-nil.
	Log io.Writer
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// Keep draining Delve after collecting enough startup diagnostics.
	const limit = 64 << 10
	if remaining := limit - l.b.Len(); remaining > 0 {
		l.b.Write(p[:min(len(p), remaining)])
	}
	return len(p), nil
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func readFrame(r *bufio.Reader) ([]byte, error) {
	size := -1
	const maxHeaderSize = 16 << 10
	used := 0
	for {
		var header strings.Builder
		for {
			part, err := r.ReadSlice('\n')
			used += len(part)
			if used > maxHeaderSize {
				return nil, errors.New("DAP headers too large")
			}
			header.Write(part)
			if err == bufio.ErrBufferFull {
				continue
			}
			if err == io.EOF && used > 0 {
				return nil, io.ErrUnexpectedEOF
			}
			if err != nil {
				return nil, err
			}
			break
		}
		line := header.String()
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return nil, fmt.Errorf("invalid DAP header %q", line)
		}
		if strings.EqualFold(strings.TrimSpace(key), "Content-Length") {
			if size != -1 {
				return nil, errors.New("duplicate Content-Length")
			}
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || n < 0 || n > maxFrameSize {
				return nil, fmt.Errorf("invalid DAP Content-Length %q", value)
			}
			size = n
		}
	}
	if size < 0 {
		return nil, errors.New("missing DAP Content-Length")
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return body, nil
}

func writeFrame(w io.Writer, body []byte) error {
	_, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(body))
	if err != nil {
		return err
	}
	_, err = w.Write(body)
	return err
}

type backend struct {
	cmd  *exec.Cmd
	conn net.Conn
	once sync.Once
}

func (b *backend) write(body []byte) error {
	return writeFrame(b.conn, body)
}

func (b *backend) close() {
	if b == nil {
		return
	}
	b.once.Do(func() {
		if b.conn != nil {
			_ = b.conn.Close()
		}
		if b.cmd != nil && b.cmd.Process != nil {
			_ = b.cmd.Process.Kill()
			_ = b.cmd.Wait()
		}
	})
}

func startBackend(dlvPath string, log io.Writer) (*backend, error) {
	cmd := exec.Command(dlvPath, "dap", "--listen=127.0.0.1:0")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	var stderr lockedBuffer
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s dap: %w", dlvPath, err)
	}
	go func() { _, _ = io.Copy(&stderr, stderrPipe) }()
	reader := bufio.NewReader(stdout)
	lineCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		line, err := reader.ReadString('\n')
		if err != nil {
			errCh <- err
			return
		}
		lineCh <- line
	}()
	var addr string
	select {
	case line := <-lineCh:
		const prefix = "DAP server listening at: "
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, prefix) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil, fmt.Errorf("unexpected dlv dap output %q: %s", line, strings.TrimSpace(stderr.String()))
		}
		addr = strings.TrimSpace(strings.TrimPrefix(line, prefix))
	case err := <-errCh:
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("dlv dap failed to start: %v: %s", err, strings.TrimSpace(stderr.String()))
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("timed out waiting for dlv dap to listen: %s", strings.TrimSpace(stderr.String()))
	}
	go func() { _, _ = io.Copy(io.Discard, reader) }()
	if log != nil {
		go func() {
			time.Sleep(100 * time.Millisecond)
			if text := strings.TrimSpace(stderr.String()); text != "" {
				fmt.Fprintln(log, text)
			}
		}()
	}
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, fmt.Errorf("connect to dlv dap at %s: %w", addr, err)
	}
	return &backend{cmd: cmd, conn: conn}, nil
}

func stringArg(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return strings.TrimSpace(v)
}

// prepareLaunch writes the mapped Go module, builds a debug binary and
// rewrites a Gofa launch request into a Delve exec launch request.
func prepareLaunch(rawArgs json.RawMessage, baseCwd string) (json.RawMessage, string, error) {
	args := map[string]any{}
	if len(rawArgs) > 0 && string(rawArgs) != "null" {
		decoder := json.NewDecoder(bytes.NewReader(rawArgs))
		decoder.UseNumber()
		if err := decoder.Decode(&args); err != nil {
			return nil, "", fmt.Errorf("invalid launch arguments: %w", err)
		}
	}
	program := stringArg(args, "program")
	cwdArg := stringArg(args, "cwd")
	base, err := filepath.Abs(baseCwd)
	if err != nil {
		return nil, "", err
	}
	resolve := func(name string) string {
		if filepath.IsAbs(name) {
			return filepath.Clean(name)
		}
		return filepath.Clean(filepath.Join(base, name))
	}
	if program == "" {
		if cwdArg != "" {
			program = cwdArg
		} else {
			program = base
		}
	}
	programPath := resolve(program)
	info, err := os.Stat(programPath)
	if err != nil {
		return nil, "", fmt.Errorf("debug program %s: %w", programPath, err)
	}
	mode := args["mode"]
	if mode != nil && mode != "debug" && mode != "test" && mode != "auto" {
		return nil, "", fmt.Errorf("unsupported Gofa debug mode %v", mode)
	}
	tests := mode == "test" || (!info.IsDir() && strings.HasSuffix(programPath, "_test.gofa"))
	var filter *regexp.Regexp
	if pattern, ok := args["testRun"]; ok {
		raw, valid := pattern.(string)
		if !tests || !valid {
			return nil, "", errors.New("testRun requires test mode and a string pattern")
		}
		filter, err = regexp.Compile(raw)
		if err != nil {
			return nil, "", fmt.Errorf("invalid testRun: %w", err)
		}
		delete(args, "testRun")
	}
	if tests && !info.IsDir() {
		if !strings.HasSuffix(programPath, ".gofa") {
			return nil, "", errors.New("test program must be a .gofa file or package directory")
		}
		programPath = filepath.Dir(programPath)
	}
	tmpRoot, err := os.MkdirTemp("", "gofa-dap-")
	if err != nil {
		return nil, "", err
	}
	cleanup := func(err error) (json.RawMessage, string, error) {
		_ = os.RemoveAll(tmpRoot)
		return nil, "", err
	}
	genDir := filepath.Join(tmpRoot, "src")
	if err := os.MkdirAll(genDir, 0700); err != nil {
		return cleanup(err)
	}
	var p *compiler.Project
	debugCwd := programPath
	pkgArg := "."
	if info.IsDir() || tests {
		p, err = compiler.NewProject(programPath, tests)
		if err != nil {
			return cleanup(err)
		}
		p.TestFilter = filter
		if err = p.Load(p.Target); err != nil {
			return cleanup(err)
		}
		if tests && len(p.Files[filepath.ToSlash(filepath.Join(p.Target, "gofa_test.go"))]) == 0 {
			if filter != nil {
				return cleanup(fmt.Errorf("no Gofa tests matching %q in %s", filter, programPath))
			}
			return cleanup(fmt.Errorf("no Gofa tests in %s", programPath))
		}
		if p.Target != "" && p.Target != "." {
			pkgArg = "./" + filepath.ToSlash(p.Target)
		}
	} else {
		if !strings.HasSuffix(programPath, ".gofa") {
			return cleanup(fmt.Errorf("debug program must be a .gofa file or package directory: %s", programPath))
		}
		src, err := os.Open(programPath)
		if err != nil {
			return cleanup(err)
		}
		p, err = compiler.CompileStandalone(programPath, src)
		_ = src.Close()
		if err != nil {
			return cleanup(err)
		}
		debugCwd = filepath.Dir(programPath)
	}
	if err := p.WriteMapped(genDir); err != nil {
		return cleanup(err)
	}
	if cwdArg != "" {
		debugCwd = resolve(cwdArg)
	}
	binDir := filepath.Join(tmpRoot, "bin")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		return cleanup(err)
	}
	binName := "gofa-debug"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	binPath := filepath.Join(binDir, binName)
	buildArgs := []string{"build"}
	if tests {
		buildArgs = []string{"test", "-c"}
	}
	build := exec.Command("go", append(buildArgs, "-gcflags=all=-N -l", "-o", binPath, pkgArg)...)
	build.Dir = genDir
	if out, err := build.CombinedOutput(); err != nil {
		text := strings.TrimSpace(string(out))
		if text != "" {
			return cleanup(fmt.Errorf("debug build failed: %w\n%s", err, text))
		}
		return cleanup(fmt.Errorf("debug build failed: %w", err))
	}
	args["mode"] = "exec"
	args["program"] = binPath
	args["cwd"] = debugCwd
	rewritten, err := json.Marshal(args)
	if err != nil {
		return cleanup(err)
	}
	return rewritten, tmpRoot, nil
}

type dapMessage struct {
	Seq        int             `json:"seq"`
	Type       string          `json:"type"`
	Command    string          `json:"command,omitempty"`
	RequestSeq int             `json:"request_seq,omitempty"`
	Success    *bool           `json:"success,omitempty"`
	Message    string          `json:"message,omitempty"`
	Arguments  json.RawMessage `json:"arguments,omitempty"`
}

type frameResult struct {
	body []byte
	err  error
}

// Keep EOF behind all preceding messages from the same stream.
func readFrames(in io.Reader, done <-chan struct{}) <-chan frameResult {
	ch := make(chan frameResult)
	go func() {
		reader := bufio.NewReader(in)
		for {
			body, err := readFrame(reader)
			select {
			case ch <- frameResult{body, err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

// Serve runs a DAP adapter over in/out, proxying to a Delve backend.
func Serve(in io.Reader, out io.Writer, opts Options) error {
	dlvPath := opts.Dlv
	if dlvPath == "" {
		dlvPath = os.Getenv("GOFA_DLV")
	}
	if dlvPath == "" {
		dlvPath = "dlv"
	}
	backend, err := startBackend(dlvPath, opts.Log)
	if err != nil {
		return err
	}
	defer backend.close()

	done := make(chan struct{})
	defer close(done)
	frontCh := readFrames(in, done)
	backCh := readFrames(backend.conn, done)

	baseCwd, _ := os.Getwd()
	tmpDir := ""
	cleanup := func() {
		if tmpDir != "" {
			_ = os.RemoveAll(tmpDir)
			tmpDir = ""
		}
	}
	defer cleanup()
	outSeq := 0
	sendOut := func(body []byte, variables bool) error {
		var msg map[string]json.RawMessage
		if err := json.Unmarshal(body, &msg); err != nil {
			return fmt.Errorf("invalid DAP response: %w", err)
		}
		outSeq++
		if msg == nil {
			return errors.New("null DAP response")
		}
		if variables {
			hideTemporaries(msg)
		}
		msg["seq"] = json.RawMessage(strconv.Itoa(outSeq))
		updated, err := json.Marshal(msg)
		if err != nil {
			updated = body
		}
		return writeFrame(out, updated)
	}
	sendError := func(requestSeq int, command, message string) error {
		outSeq++
		body, _ := json.Marshal(map[string]any{
			"seq": outSeq, "type": "response", "request_seq": requestSeq, "success": false,
			"command": command, "message": message,
			"body": map[string]any{"error": map[string]any{"id": 3000, "format": message, "showUser": true}},
		})
		return writeFrame(out, body)
	}
	disconnectSeq := 0
	for {
		select {
		case frame := <-frontCh:
			if frame.err == io.EOF {
				return nil
			}
			if frame.err != nil {
				return frame.err
			}
			body := frame.body
			var msg dapMessage
			if err := json.Unmarshal(body, &msg); err != nil {
				return fmt.Errorf("invalid DAP request: %w", err)
			}
			if msg.Type == "request" && msg.Command == "launch" {
				if tmpDir != "" {
					if err := sendError(msg.Seq, msg.Command, "debug session already launched"); err != nil {
						return err
					}
					continue
				}
				rewritten, dir, err := prepareLaunch(msg.Arguments, baseCwd)
				if err != nil {
					if err := sendError(msg.Seq, msg.Command, err.Error()); err != nil {
						return err
					}
					continue
				}
				tmpDir = dir
				var req map[string]json.RawMessage
				if err := json.Unmarshal(body, &req); err != nil {
					return err
				}
				req["arguments"] = json.RawMessage(rewritten)
				forward, err := json.Marshal(req)
				if err != nil {
					return err
				}
				if err := backend.write(forward); err != nil {
					return err
				}
				continue
			}
			if msg.Type == "request" && msg.Command == "disconnect" {
				disconnectSeq = msg.Seq
			}
			if err := backend.write(body); err != nil {
				return err
			}
		case frame := <-backCh:
			if frame.err == io.EOF {
				return nil
			}
			if frame.err != nil {
				return frame.err
			}
			body := frame.body
			var msg dapMessage
			_ = json.Unmarshal(body, &msg)
			if err := sendOut(body, msg.Type == "response" && msg.Command == "variables"); err != nil {
				return err
			}
			if msg.Type == "response" && disconnectSeq != 0 && msg.RequestSeq == disconnectSeq {
				return nil
			}
		}
	}
}

// Match lowerer temporaries, error propagation zero values and callback
// adapter parameters. Delve wraps shadowed local names in parentheses.
var temporaryName = regexp.MustCompile(`^__gofa([0-9]+|Zero[0-9]*|Arg[0-9]+)$`)

func isTemporary(name string) bool {
	if len(name) >= 2 && name[0] == '(' && name[len(name)-1] == ')' {
		name = name[1 : len(name)-1]
	}
	return temporaryName.MatchString(name)
}

func hideTemporaries(msg map[string]json.RawMessage) {
	var body map[string]json.RawMessage
	var vars []json.RawMessage
	if json.Unmarshal(msg["body"], &body) != nil || json.Unmarshal(body["variables"], &vars) != nil {
		return
	}
	keep := vars[:0]
	for _, v := range vars {
		var item struct{ Name string }
		if json.Unmarshal(v, &item) != nil || !isTemporary(item.Name) {
			keep = append(keep, v)
		}
	}
	if len(keep) != len(vars) {
		body["variables"], _ = json.Marshal(keep)
		msg["body"], _ = json.Marshal(body)
	}
}
