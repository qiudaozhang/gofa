package compiler

import (
	"path/filepath"
	"strings"
	"testing"
)

func memberNames(members []Member) map[string]Member {
	out := map[string]Member{}
	for _, m := range members {
		out[m.Name] = m
	}
	return out
}

func completeAtMarker(t *testing.T, src, marker string) []Member {
	t.Helper()
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/complete\n\ngo 1.23\n")
	file := filepath.Join(root, "main.gora")
	put(t, file, src)
	offset := strings.Index(src, marker) + len(marker)
	if offset < len(marker) {
		t.Fatalf("marker %q not found", marker)
	}
	var checker Checker
	return checker.CompleteAt(file, map[string][]byte{file: []byte(src)}, offset)
}

func TestCompleteLocalMembers(t *testing.T) {
	src := `struct Task {
    title: string
    priority: int
    fn label() -> string => self.title
    mut fn bump() { self.priority += 1 }
}
fn main() {
    var task = Task { title: "x", priority: 1 }
    task.
}
`
	members := memberNames(completeAtMarker(t, src, "task."))
	for _, name := range []string{"title", "priority", "label", "bump"} {
		if _, ok := members[name]; !ok {
			t.Fatalf("missing member %s in %+v", name, members)
		}
	}
	if got := members["title"]; got.Kind != "field" || got.Detail != "title: string" {
		t.Fatalf("title member = %+v", got)
	}
	if got := members["label"]; got.Kind != "method" || got.Detail != "fn label() -> string" {
		t.Fatalf("label member = %+v", got)
	}
	if got := members["bump"]; got.Detail != "mut fn bump()" {
		t.Fatalf("bump member = %+v", got)
	}
}

func TestCompleteGenericAndConstraintMembers(t *testing.T) {
	box := `struct Box<T> {
    value: T
    fn get() -> T => self.value
}
fn main() {
    let b = Box<int> { value: 1 }
    b.
}
`
	members := memberNames(completeAtMarker(t, box, "b."))
	if got := members["value"]; got.Detail != "value: int" {
		t.Fatalf("value member = %+v", got)
	}
	if got := members["get"]; got.Detail != "fn get() -> int" {
		t.Fatalf("get member = %+v", got)
	}

	constraint := `interface Named {
    fn name() -> string
}
fn show<T: Named>(x: T) {
    x.
}
fn main() {}
`
	members = memberNames(completeAtMarker(t, constraint, "x."))
	if got, ok := members["name"]; !ok || got.Kind != "method" {
		t.Fatalf("constraint members = %+v", members)
	}
}

func TestCompleteGoAndCollectionMembers(t *testing.T) {
	goSrc := `import "time"
fn main() {
    let now = time.Now()
    now.
}
`
	members := memberNames(completeAtMarker(t, goSrc, "now."))
	for _, name := range []string{"Add", "Before", "Format"} {
		if got, ok := members[name]; !ok || got.Kind != "method" {
			t.Fatalf("missing Go method %s in %+v", name, members)
		}
	}

	list := `fn main() {
    var xs = [1, 2]
    xs.
}
`
	members = memberNames(completeAtMarker(t, list, "xs."))
	for _, name := range []string{"get", "push", "map", "filter", "clone"} {
		if _, ok := members[name]; !ok {
			t.Fatalf("missing list method %s in %+v", name, members)
		}
	}
}

func TestCompleteSafeAccessAndPartialName(t *testing.T) {
	src := `struct Task {
    title: string
    fn label() -> string => self.title
}
fn maybe() -> Task? => nil
fn main() {
    let t = maybe()
    t?.
}
`
	members := memberNames(completeAtMarker(t, src, "t?."))
	if _, ok := members["title"]; !ok {
		t.Fatalf("safe access members = %+v", members)
	}
	partial := strings.Replace(src, "t?.", "t.ti", 1)
	members = memberNames(completeAtMarker(t, partial, "t.ti"))
	if _, ok := members["title"]; !ok {
		t.Fatalf("partial member completion = %+v", members)
	}
}

func TestCompleteSkipsPackageSelectors(t *testing.T) {
	src := `import "strconv"
fn main() {
    strconv.
}
`
	if members := completeAtMarker(t, src, "strconv."); len(members) != 0 {
		t.Fatalf("package selector should stay on package completion path: %+v", members)
	}
}

func TestCompleteCrossPackagePublicMembers(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/completepkg\n\ngo 1.23\n")
	put(t, filepath.Join(root, "model/model.gora"), `package model
pub struct User {
    pub name: string
    secret: int
    pub fn label() -> string => self.name
}
pub fn makeUser() -> User => User { name: "Ada", secret: 1 }
`)
	src := `import gora "model" as m
fn main() {
    let u = m.makeUser()
    u.
}
`
	put(t, filepath.Join(root, "main.gora"), src)
	file := filepath.Join(root, "main.gora")
	offset := strings.Index(src, "u.") + len("u.")
	var checker Checker
	members := memberNames(checker.CompleteAt(file, map[string][]byte{file: []byte(src)}, offset))
	if _, ok := members["name"]; !ok {
		t.Fatalf("missing public field in %+v", members)
	}
	if _, ok := members["label"]; !ok {
		t.Fatalf("missing public method in %+v", members)
	}
	if _, ok := members["secret"]; ok {
		t.Fatalf("private field leaked into completion: %+v", members)
	}
}
