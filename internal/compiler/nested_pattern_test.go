package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNestedPatterns(t *testing.T) {
	bin := compileBinary(t, `struct WxErr {
    errcode: int
    msg: string
}
enum Event {
    Paid(err: WxErr?)
    Code(value: int)
    Idle
}
fn describe(opt: WxErr?) -> string {
    return match opt {
        Some(WxErr { errcode: 40001 }) => "refresh",
        Some(WxErr { errcode }) if errcode != 0 => "err:${errcode}",
        Some(WxErr { msg }) => "msg:${msg}",
        nil => "nil",
    }
}
fn eventText(event: Event) -> string {
    return match event {
        Event.Paid(Some(WxErr { errcode: 40001, msg })) => "refresh:${msg}",
        Event.Paid(Some(WxErr { errcode })) => "paid:${errcode}",
        Event.Paid(nil) => "paid:nil",
        Event.Code(40001) => "code:refresh",
        Event.Code(value) if value > 0 => "code:${value}",
        Event.Code(_) => "code:other",
        Event.Idle => "idle",
    }
}
fn direct(wx: WxErr) -> string {
    return match wx {
        WxErr { errcode: 40001, msg } => "sync:${msg}",
        WxErr { errcode, msg: _ } => "other:${errcode}",
    }
}
fn main() {
    let refresh: WxErr? = WxErr { errcode: 40001, msg: "ok" }
    let bad: WxErr? = WxErr { errcode: 500, msg: "bad" }
    let zero: WxErr? = WxErr { errcode: 0, msg: "zero" }
    println(describe(refresh))
    println(describe(bad))
    println(describe(zero))
    println(describe(nil))
    let token: WxErr? = WxErr { errcode: 40001, msg: "token" }
    let other: WxErr? = WxErr { errcode: 2, msg: "x" }
    println(eventText(Event.Paid(token)))
    println(eventText(Event.Paid(other)))
    println(eventText(Event.Paid(nil)))
    println(eventText(Event.Code(40001)))
    println(eventText(Event.Code(7)))
    println(eventText(Event.Code(-1)))
    println(eventText(Event.Idle))
    println(direct(WxErr { errcode: 40001, msg: "sync" }))
    println(direct(WxErr { errcode: 9, msg: "no" }))
}`)
	out, err := exec.Command(bin).CombinedOutput()
	want := strings.Join([]string{
		"refresh", "err:500", "msg:zero", "nil",
		"refresh:token", "paid:2", "paid:nil", "code:refresh", "code:7", "code:other", "idle",
		"sync:sync", "other:9",
	}, "\n") + "\n"
	if err != nil || strings.ReplaceAll(string(out), "\r\n", "\n") != want {
		t.Fatalf("%v:\n%s\nwant:\n%s", err, out, want)
	}
}

func TestNestedPatternsCrossPackage(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/nested\n\ngo 1.23\n")
	put(t, filepath.Join(root, "lib/lib.gofa"), `package lib
pub struct Info {
    pub code: int
    pub text: string
}
pub enum Result {
    Ok(info: Info)
    Fail(code: int)
}`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "lib"
fn render(r: lib.Result) -> string {
    return match r {
        lib.Result.Ok(lib.Info { code: 0, text }) => "ok:${text}",
        lib.Result.Ok(lib.Info { code }) => "ok:${code}",
        lib.Result.Fail(500) => "fail:server",
        lib.Result.Fail(code) => "fail:${code}",
    }
}
fn main() {
    println(render(lib.Result.Ok(lib.Info { code: 0, text: "yes" })))
    println(render(lib.Result.Ok(lib.Info { code: 4, text: "no" })))
    println(render(lib.Result.Fail(500)))
    println(render(lib.Result.Fail(404)))
}`)
	runGenerated(t, runProject(t, root, false), map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // ok:yes
 // ok:4
 // fail:server
 // fail:404
}
`})
}

func TestNestedPatternDiagnostics(t *testing.T) {
	for src, want := range map[string]string{
		`struct E { code: int } fn f(e: E?) -> int { return match e { Some(E { code: 1 }) => 1 } }`:           "missing nil",
		`struct E { code: int } fn f(e: E) -> int { return match e { E { nope: 1 } => 1 } }`:                  "unknown field nope",
		`struct E { code: int } fn f(e: E) -> int { return match e { Other { code: 1 } => 1, _ => 0 } }`:      "does not match",
		`struct E { code: int } fn f(e: E) -> int { return match e { E { code: "x" } => 1, _ => 0 } }`:        "cannot use string",
		`struct E { code: int } fn f(e: E) -> int { return match e { Some(E { code: 1 }) => 1, _ => 0 } }`:    "Some pattern requires optional",
		`struct E { code: int } fn f(e: int) -> int { return match e { E { code: 1 } => 1, _ => 0 } }`:        "requires a struct",
		`struct E { code: int } fn f(e: E) -> int { return match e { E { code: 1, code: 2 } => 1, _ => 0 } }`: "duplicate field code",
	} {
		if _, err := CompileStandalone(filepath.Join(t.TempDir(), "main.gofa"), strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %s got %v", src, want, err)
		}
	}
}
