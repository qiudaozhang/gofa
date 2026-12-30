package compiler

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"text/scanner"
	"unicode"
)

// Stable machine-readable diagnostic identifiers sent to editors/LSP.
// The command-line output intentionally omits these identifiers and relies on
// the source position, message and optional hint.
const (
	CodeUnknownName          = "gofa.unknown-name"
	CodeSemanticError        = "gofa.semantic-error"
	CodeDuplicateDeclaration = "gofa.duplicate-declaration"
	CodeUnhandledError       = "gofa.unhandled-error"
	CodeImportUnresolved     = "gofa.import-unresolved"
	CodeNonExhaustiveMatch   = "gofa.non-exhaustive-match"
)

var diagnosticCodes = []string{
	CodeUnknownName,
	CodeSemanticError,
	CodeDuplicateDeclaration,
	CodeUnhandledError,
	CodeImportUnresolved,
	CodeNonExhaustiveMatch,
}

// ErrorFixes records safe edits for the checked call site.
type ErrorFixes struct {
	CatchOffset int // byte offset after the closing parenthesis, or zero
}

// Diagnostic carries a source position, a symbolic identifier and a message.
// Compiler-generated diagnostics use this type directly; diagnostics that
// originate in generated Go are converted at the codegen boundary.
type Diagnostic struct {
	ErrorFixes
	Pos     scanner.Position
	Code    string
	Message string
	cause   error
}

func (d *Diagnostic) Unwrap() error { return d.cause }

func (d *Diagnostic) Error() string {
	body := d.Message
	if d.Code != "" {
		body = d.Code + ": " + body
	}
	if d.Pos.Filename == "" && d.Pos.Line == 0 {
		return body
	}
	return d.Pos.String() + ": " + body
}

// DiagnosticList groups several recoverable errors from the same phase. The
// language server publishes every entry and the CLI prints each with its
// source snippet.
type DiagnosticList struct {
	Items []*Diagnostic
}

func (l *DiagnosticList) Error() string {
	parts := make([]string, len(l.Items))
	for i, d := range l.Items {
		parts[i] = d.Error()
	}
	return strings.Join(parts, "\n")
}

func (l *DiagnosticList) Unwrap() []error {
	out := make([]error, len(l.Items))
	for i, d := range l.Items {
		out[i] = d
	}
	return out
}

func newDiagnostic(pos scanner.Position, message string) *Diagnostic {
	code, rest := splitCode(message)
	if code == "" {
		code = classifyCode(message)
	}
	return &Diagnostic{Pos: pos, Code: code, Message: rest}
}

func splitCode(message string) (string, string) {
	for _, code := range diagnosticCodes {
		prefix := code + ":"
		if strings.HasPrefix(message, prefix) {
			return code, strings.TrimSpace(message[len(prefix):])
		}
	}
	return "", message
}

func classifyCode(message string) string {
	switch {
	case strings.Contains(message, "unhandled error"):
		return CodeUnhandledError
	case strings.Contains(message, "non-exhaustive"):
		return CodeNonExhaustiveMatch
	case strings.Contains(message, "go list") || strings.Contains(message, "go work") ||
		strings.Contains(message, "go.work") || strings.Contains(message, "GOWORK") ||
		strings.Contains(message, "cannot resolve") || strings.Contains(message, "go.mod"):
		return CodeImportUnresolved
	case strings.Contains(message, "undefined:") || strings.Contains(message, "unknown "):
		return CodeUnknownName
	case strings.Contains(message, "duplicate "):
		return CodeDuplicateDeclaration
	case strings.Contains(message, "cannot use"), strings.Contains(message, "overflows"):
		return CodeSemanticError
	default:
		return ""
	}
}

func fail(pos scanner.Position, format string, args ...any) {
	panic(newDiagnostic(pos, fmt.Sprintf(format, args...)))
}

func failCode(pos scanner.Position, code, format string, args ...any) {
	panic(&Diagnostic{Pos: pos, Code: code, Message: fmt.Sprintf(format, args...)})
}

func recoverDiagnostic(err *error) {
	if v := recover(); v != nil {
		if d, ok := v.(*Diagnostic); ok {
			*err = d
		} else if d, ok := v.(Diagnostic); ok {
			*err = &d
		} else {
			panic(v)
		}
	}
}

// collector accumulates recoverable diagnostics during a semantic pass.
type collector struct {
	items []*Diagnostic
}

func (c *collector) report(pos scanner.Position, format string, args ...any) {
	c.items = append(c.items, newDiagnostic(pos, fmt.Sprintf(format, args...)))
}

func (c *collector) reportCode(pos scanner.Position, code, format string, args ...any) *Diagnostic {
	d := &Diagnostic{Pos: pos, Code: code, Message: fmt.Sprintf(format, args...)}
	c.items = append(c.items, d)
	return d
}

func (c *collector) err() error {
	if len(c.items) == 0 {
		return nil
	}
	return &DiagnosticList{Items: c.items}
}

var atSource = regexp.MustCompile(`(?m)^(.+\.gofa):(\d+):(\d+): (.+)$`)

type Problem struct {
	ErrorFixes
	File, Message, Code string
	Line, Column        int
}

func problemFromDiagnostic(d *Diagnostic) Problem {
	p := Problem{ErrorFixes: d.ErrorFixes, File: d.Pos.Filename, Line: d.Pos.Line, Column: d.Pos.Column, Code: d.Code, Message: d.Message}
	if p.Line < 1 {
		p.Line = 1
	}
	if p.Column < 1 {
		p.Column = 1
	}
	return p
}

func locateLegacy(err error) Problem {
	p := Problem{Message: err.Error(), Line: 1, Column: 1}
	if m := atSource.FindStringSubmatch(p.Message); m != nil {
		p.File = m[1]
		p.Line, _ = strconv.Atoi(m[2])
		p.Column, _ = strconv.Atoi(m[3])
		p.Message = m[4]
	}
	p.Code = classifyCode(p.Message)
	return p
}

// Diagnostics returns every recoverable problem carried by err.
func Diagnostics(err error) []Problem {
	if err == nil {
		return nil
	}
	var list *DiagnosticList
	if errors.As(err, &list) && list != nil {
		out := make([]Problem, len(list.Items))
		for i, d := range list.Items {
			out[i] = problemFromDiagnostic(d)
		}
		return out
	}
	var d *Diagnostic
	if errors.As(err, &d) && d != nil {
		return []Problem{problemFromDiagnostic(d)}
	}
	return []Problem{locateLegacy(err)}
}

func Locate(err error) Problem {
	problems := Diagnostics(err)
	if len(problems) == 0 {
		return Problem{Message: err.Error(), Line: 1, Column: 1}
	}
	return problems[0]
}

func Explain(err error) string {
	problems := Diagnostics(err)
	if len(problems) == 0 {
		return err.Error()
	}
	parts := make([]string, len(problems))
	for i, p := range problems {
		parts[i] = explainProblem(p)
	}
	return strings.Join(parts, "\n")
}

// Extent returns the number of runes covered by the token starting at a
// 1-based scanner column. It keeps CLI underlines and LSP diagnostic ranges on
// the full token instead of a single character. Unknown punctuation and
// out-of-range columns fall back to one rune.
func Extent(line string, column int) int {
	runes := []rune(line)
	start := column - 1
	if start < 0 || start >= len(runes) {
		return 1
	}
	r := runes[start]
	switch {
	case unicode.IsLetter(r) || r == '_' || unicode.IsDigit(r):
		i := start + 1
		for i < len(runes) && (unicode.IsLetter(runes[i]) || runes[i] == '_' || unicode.IsDigit(runes[i])) {
			i++
		}
		return i - start
	case r == '"':
		i := start + 1
		for i < len(runes) {
			if runes[i] == '\\' {
				i += 2
				continue
			}
			if runes[i] == '"' {
				return i - start + 1
			}
			i++
		}
		return len(runes) - start
	case r == '`':
		for i := start + 1; i < len(runes); i++ {
			if runes[i] == '`' {
				return i - start + 1
			}
		}
		return len(runes) - start
	default:
		return 1
	}
}

func displayMessage(p Problem) string {
	for _, code := range diagnosticCodes {
		if strings.HasPrefix(p.Message, code+": ") {
			return strings.TrimPrefix(p.Message, code+": ")
		}
	}
	return p.Message
}

func explainProblem(p Problem) string {
	msg := displayMessage(p)
	if p.File == "" {
		return "error: " + msg
	}
	b, readErr := os.ReadFile(p.File)
	if readErr != nil {
		return formatProblem(p)
	}
	lines := strings.Split(string(b), "\n")
	if p.Line < 1 || p.Line > len(lines) {
		return formatProblem(p)
	}
	line := lines[p.Line-1]
	indent := []rune(line)
	indent = indent[:min(max(p.Column-1, 0), len(indent))]
	for i, r := range indent {
		if r != '\t' {
			indent[i] = ' '
		}
	}
	width := Extent(line, p.Column)
	out := fmt.Sprintf("%s:%d:%d: error: %s\n  %s\n  %s%s", p.File, p.Line, p.Column, msg, line, string(indent), strings.Repeat("^", width))
	if p.Code == CodeUnhandledError {
		out += "\n  提示：用 catch 就地处理错误。普通调用也可在声明 throws 的函数中自动传播。"
	}
	return out
}

func formatProblem(p Problem) string {
	if p.File != "" {
		return fmt.Sprintf("%s:%d:%d: error: %s", p.File, p.Line, p.Column, displayMessage(p))
	}
	return "error: " + displayMessage(p)
}
