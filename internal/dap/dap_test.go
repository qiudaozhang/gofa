package dap

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareLaunchBuildsMappedDebugBinary(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.org/dapdemo\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(root, "main.gofa"), `fn add(a: int, b: int) -> int {
    let sum = if a > 0 { a + b } else { 0 }
    return sum
}
fn main() {
    let value = add(2, 3)
    println(value)
}
`)
	args, _ := json.Marshal(map[string]any{"program": root, "args": []string{"one"}})
	rewritten, tmp, err := prepareLaunch(args, root)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	var launch map[string]any
	if err := json.Unmarshal(rewritten, &launch); err != nil {
		t.Fatal(err)
	}
	if launch["mode"] != "exec" {
		t.Fatalf("mode = %v, want exec", launch["mode"])
	}
	bin, _ := launch["program"].(string)
	if !filepath.IsAbs(bin) {
		t.Fatalf("debug binary path is not absolute: %q", bin)
	}
	cmd := exec.Command(bin)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "5" {
		t.Fatalf("debug binary: %v: %q", err, out)
	}
	if launch["cwd"] != root {
		t.Fatalf("cwd = %v, want %s", launch["cwd"], root)
	}
}

func TestRejectTestRunOutsideTestMode(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "main.gofa"), "fn main() {}")
	for _, args := range []string{`{"program":"main.gofa","testRun":"example"}`, `{"mode":"test","testRun":"["}`, `{"mode":"test","testRun":1}`} {
		if _, _, err := prepareLaunch(json.RawMessage(args), root); err == nil || !strings.Contains(err.Error(), "testRun") {
			t.Fatalf("%s: %v", args, err)
		}
	}
}

func TestPrepareLaunchRejectsInvalidProgram(t *testing.T) {
	if _, _, err := prepareLaunch(json.RawMessage(`{"program":"/does/not/exist.gofa"}`), t.TempDir()); err == nil {
		t.Fatal("expected error for missing program")
	}
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "bad.gofa"), "fn main( {\n")
	if _, _, err := prepareLaunch(json.RawMessage(`{"program":"bad.gofa"}`), root); err == nil {
		t.Fatal("expected compile error for invalid program")
	}
}

type testClient struct {
	t        *testing.T
	in       io.WriteCloser
	out      *bufio.Reader
	seq      int
	msgs     chan map[string]any
	done     chan struct{}
	serveErr error
}

func newTestClient(t *testing.T, opts Options) *testClient {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &testClient{t: t, in: inW, out: bufio.NewReader(outR), msgs: make(chan map[string]any, 128), done: make(chan struct{})}
	go func() {
		c.serveErr = Serve(inR, outW, opts)
		_ = outW.Close()
		close(c.done)
	}()
	go func() {
		for {
			body, err := readFrame(c.out)
			if err != nil {
				return
			}
			var msg map[string]any
			if json.Unmarshal(body, &msg) == nil {
				c.msgs <- msg
			}
		}
	}()
	t.Cleanup(func() {
		_ = inW.Close()
		select {
		case <-c.done:
		case <-time.After(5 * time.Second):
			t.Errorf("DAP server did not stop")
		}
	})
	return c
}

func (c *testClient) request(command string, args any) int {
	c.t.Helper()
	c.seq++
	body, _ := json.Marshal(map[string]any{"seq": c.seq, "type": "request", "command": command, "arguments": args})
	if err := writeFrame(c.in, body); err != nil {
		c.t.Fatal(err)
	}
	return c.seq
}

func (c *testClient) waitResponse(seq int, timeout time.Duration) map[string]any {
	c.t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case msg := <-c.msgs:
			if msg["type"] == "response" && int(msg["request_seq"].(float64)) == seq {
				return msg
			}
		case <-deadline:
			c.t.Fatalf("timed out waiting for response %d", seq)
		}
	}
}

func delveSupportsGoVersion(version string) bool {
	version = strings.TrimPrefix(version, "go")
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return true
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(strings.TrimFunc(parts[1], func(r rune) bool { return r < '0' || r > '9' }))
	if err1 != nil || err2 != nil || major != 1 {
		return major > 1
	}
	return minor >= 25
}

func TestDAPServeWithDelveBreakpoint(t *testing.T) {
	t.Run("program", func(t *testing.T) { checkBreakpoint(t, false) })
	t.Run("test", func(t *testing.T) { checkBreakpoint(t, true) })
}

func checkBreakpoint(t *testing.T, tests bool) {
	dlv, err := exec.LookPath("dlv")
	if err != nil {
		t.Skip("dlv is not installed")
	}
	if !delveSupportsGoVersion(runtime.Version()) {
		t.Skipf("dlv requires a newer Go toolchain than %s", runtime.Version())
	}
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.org/dapbreak\n\ngo 1.23\n")
	source := filepath.Join(root, "main.gofa")
	writeTestFile(t, source, `fn add(a: int, b: int) -> int {
    let sum = if a > 0 { a + b } else { 0 }
    return sum
}
fn main() {
    let value = add(2, 3)
    println("value", value)
}
`)
	launchArgs := map[string]any{"program": root}
	if tests {
		source = filepath.Join(root, "main_test.gofa")
		writeTestFile(t, source, `test "addition" {
    let sum = if true { add(2, 3) } else { 0 }
    assert sum == 5
}
`)
		launchArgs["mode"] = "test"
		launchArgs["testRun"] = "^addition$"
	}
	c := newTestClient(t, Options{Dlv: dlv})
	resp := c.waitResponse(c.request("initialize", map[string]any{
		"adapterID": "gofa", "clientID": "gofa-test", "linesStartAt1": true, "columnsStartAt1": true, "pathFormat": "path",
	}), 10*time.Second)
	if resp["success"] != true {
		t.Fatalf("initialize failed: %+v", resp)
	}
	launchSeq := c.request("launch", launchArgs)
	// Wait for launch and configuration sequence while ignoring output/initialized events.
	launch := c.waitResponse(launchSeq, 30*time.Second)
	if launch["success"] != true {
		t.Fatalf("launch failed: %+v", launch)
	}
	bpSeq := c.request("setBreakpoints", map[string]any{
		"source": map[string]any{"path": source}, "breakpoints": []map[string]any{{"line": 3}},
	})
	bp := c.waitResponse(bpSeq, 10*time.Second)
	if bp["success"] != true {
		t.Fatalf("setBreakpoints failed: %+v", bp)
	}
	c.request("configurationDone", map[string]any{})
	var stopped map[string]any
	deadline := time.After(20 * time.Second)
	for stopped == nil {
		select {
		case msg := <-c.msgs:
			if msg["type"] == "event" && msg["event"] == "stopped" {
				stopped = msg
			}
		case <-deadline:
			t.Fatal("timed out waiting for stopped event")
		}
	}
	body := stopped["body"].(map[string]any)
	threadID := int(body["threadId"].(float64))
	stack := c.waitResponse(c.request("stackTrace", map[string]any{"threadId": threadID}), 10*time.Second)
	if stack["success"] != true {
		t.Fatalf("stackTrace failed: %+v", stack)
	}
	frames := stack["body"].(map[string]any)["stackFrames"].([]any)
	if len(frames) == 0 {
		t.Fatal("empty stack trace")
	}
	top := frames[0].(map[string]any)
	src, _ := top["source"].(map[string]any)
	if src["path"] != source || int(top["line"].(float64)) != 3 {
		t.Fatalf("top frame = %+v, want %s:3", top, source)
	}
	frameID := int(top["id"].(float64))
	scopes := c.waitResponse(c.request("scopes", map[string]any{"frameId": frameID}), 10*time.Second)
	if scopes["success"] != true {
		t.Fatalf("scopes failed: %+v", scopes)
	}
	scopeItems := scopes["body"].(map[string]any)["scopes"].([]any)
	localsRef := int(scopeItems[0].(map[string]any)["variablesReference"].(float64))
	vars := c.waitResponse(c.request("variables", map[string]any{"variablesReference": localsRef}), 10*time.Second)
	if vars["success"] != true {
		t.Fatalf("variables failed: %+v", vars)
	}
	foundSum := false
	for _, item := range vars["body"].(map[string]any)["variables"].([]any) {
		v := item.(map[string]any)
		if name, _ := v["name"].(string); strings.HasPrefix(strings.Trim(name, "()"), "__gofa") {
			t.Fatalf("generated local leaked through DAP: %v", v)
		}
		if v["name"] == "sum" && strings.Contains(v["value"].(string), "5") {
			foundSum = true
		}
	}
	if !foundSum {
		t.Fatalf("local variable sum=5 not found: %+v", vars["body"])
	}
	discSeq := c.request("disconnect", map[string]any{})
	disc := c.waitResponse(discSeq, 10*time.Second)
	if disc["success"] != true {
		t.Fatalf("disconnect failed: %+v", disc)
	}
	select {
	case <-c.done:
		if c.serveErr != nil {
			t.Fatalf("Serve returned %v", c.serveErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not exit after disconnect")
	}
}

func TestDAPServeMissingDelve(t *testing.T) {
	// Avoid relying on PATH: a guaranteed missing absolute path must fail early.
	missing := filepath.Join(t.TempDir(), "definitely-missing-dlv")
	if runtime.GOOS == "windows" {
		missing += ".exe"
	}
	inR, inW := io.Pipe()
	defer inW.Close()
	var out strings.Builder
	if err := Serve(inR, &out, Options{Dlv: missing}); err == nil {
		t.Fatal("expected missing delve error")
	}
}

func TestFrameBoundaries(t *testing.T) {
	for _, raw := range []string{"Content-Length: 2\r\n", "Content-Length: 2\r\n\r\n", "X: value\n"} {
		if _, err := readFrame(bufio.NewReader(strings.NewReader(raw))); err != io.ErrUnexpectedEOF {
			t.Fatalf("%q: %v", raw, err)
		}
	}
	raw := "X: " + strings.Repeat("x", 16384) + "\nContent-Length: 0\n\n"
	if _, err := readFrame(bufio.NewReader(strings.NewReader(raw))); err == nil {
		t.Fatal("accepted oversized header")
	}
	done := make(chan struct{})
	defer close(done)
	frames := readFrames(strings.NewReader("Content-Length: 2\r\n\r\n{}"), done)
	if f := <-frames; string(f.body) != "{}" || f.err != nil {
		t.Fatalf("lost final frame: %+v", f)
	}
	if f := <-frames; f.err != io.EOF {
		t.Fatalf("expected EOF: %+v", f)
	}
}

func TestLaunchTestFile(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.org/debugtests\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(root, "lib", "math.gofa"), "package math\nfn answer() -> int => 42\n")
	if _, _, err := prepareLaunch(json.RawMessage(`{"program":"lib","mode":"test"}`), root); err == nil || !strings.Contains(err.Error(), "no Gofa tests") {
		t.Fatalf("missing tests: %v", err)
	}
	writeTestFile(t, filepath.Join(root, "lib", "math_test.gofa"), `package math
test "selected" { assert answer() == 42 }
test "other" { assert false }
`)
	raw, tmp, err := prepareLaunch(json.RawMessage(`{"program":"lib/math_test.gofa","args":["-test.v","-test.run=^TestGofa$/^selected$"]}`), root)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)
	var launch struct {
		Program, Cwd, Mode string
		Args               []string
	}
	if err := json.Unmarshal(raw, &launch); err != nil {
		t.Fatal(err)
	}
	if launch.Mode != "exec" || launch.Cwd != filepath.Join(root, "lib") {
		t.Fatal(string(raw))
	}
	cmd := exec.Command(launch.Program, launch.Args...)
	cmd.Dir = launch.Cwd
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "TestGofa/selected") {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestHideTemporaries(t *testing.T) {
	msg := map[string]json.RawMessage{"body": json.RawMessage(`{"variables":[{"name":"__gofa15"},{"name":"__gofa15x","variablesReference":42},{"name":"sum"}],"extra":true}`)}
	hideTemporaries(msg)
	if got := string(msg["body"]); strings.Contains(got, `"__gofa15"`) || !strings.Contains(got, `"variablesReference":42`) || !strings.Contains(got, `"sum"`) || !strings.Contains(got, `"extra":true`) {
		t.Fatal(got)
	}
}

func TestHideTemporaryVariants(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"all hidden", `{"variables":[{"name":"__gofa1"},{"name":"__gofaZero"},{"name":"__gofaZero12"},{"name":"__gofaArg0"},{"name":"(__gofa42)"}]}`, `{"variables":[]}`},
		{"similar names", `{"variables":[{"name":"__gofaArg"},{"name":"__gofaZeroX"},{"name":"my__gofa1"},{"name":"__gofa2.field"},{"name":"(__gofa1"},{"name":"__gofa1)"},{"name":"__gofaPrivateCount"}]}`, ""},
		{"preserve expansion and order", `{"variables":[{"name":"x","evaluateName":"x","variablesReference":42},{"name":"__gofaZero1"},{"name":"y","value":"__gofa1"}]}`, `{"variables":[{"name":"x","evaluateName":"x","variablesReference":42},{"name":"y","value":"__gofa1"}]}`},
		{"empty", `{"variables":[]}`, ""},
		{"error", `{"error":{"id":12}}`, ""},
		{"malformed", `{"variables":"unexpected"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := map[string]json.RawMessage{"body": json.RawMessage(tc.body)}
			hideTemporaries(msg)
			want := tc.want
			if want == "" {
				want = tc.body
			}
			if got := string(msg["body"]); got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		})
	}
}
