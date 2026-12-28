package compiler

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"text/scanner"
)

// Diagnostic carries a source position, a stable error code and a message.
// Compiler-generated diagnostics use this type directly; diagnostics that
// originate in generated Go are converted at the codegen boundary.
type Diagnostic struct {
	Pos     scanner.Position
	Code    string
	Message string
}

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
	if len(message) >= 7 && message[0] == 'E' && message[5] == ':' &&
		message[1] >= '0' && message[1] <= '9' &&
		message[2] >= '0' && message[2] <= '9' &&
		message[3] >= '0' && message[3] <= '9' &&
		message[4] >= '0' && message[4] <= '9' {
		return message[:5], strings.TrimSpace(message[6:])
	}
	return "", message
}

func classifyCode(message string) string {
	switch {
	case strings.HasPrefix(message, "E0201:"):
		return "E0201"
	case strings.HasPrefix(message, "E0301:"):
		return "E0301"
	case strings.Contains(message, "non-exhaustive"):
		return "E0401"
	case strings.Contains(message, "undefined:") || strings.Contains(message, "unknown "):
		return "E0102"
	case strings.Contains(message, "cannot use"), strings.Contains(message, "overflows"):
		return "E0103"
	case strings.Contains(message, "duplicate "):
		return "E0104"
	default:
		return "E0100"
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

func (c *collector) reportCode(pos scanner.Position, code, format string, args ...any) {
	c.items = append(c.items, &Diagnostic{Pos: pos, Code: code, Message: fmt.Sprintf(format, args...)})
}

func (c *collector) err() error {
	if len(c.items) == 0 {
		return nil
	}
	return &DiagnosticList{Items: c.items}
}

var atSource = regexp.MustCompile(`(?m)^(.+\.gofa):(\d+):(\d+): (.+)$`)

type Problem struct {
	File, Message, Code string
	Line, Column        int
}

func problemFromDiagnostic(d *Diagnostic) Problem {
	p := Problem{File: d.Pos.Filename, Line: d.Pos.Line, Column: d.Pos.Column, Code: d.Code, Message: d.Message}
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

func explainProblem(p Problem) string {
	if p.File == "" {
		if p.Code != "" && !strings.HasPrefix(p.Message, p.Code+": ") {
			return p.Code + ": " + p.Message
		}
		return p.Message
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
	msg := strings.TrimPrefix(p.Message, p.Code+": ")
	return fmt.Sprintf("%s:%d:%d: %s: %s\n  %s\n  %s^", p.File, p.Line, p.Column, p.Code, msg, line, string(indent))
}

func formatProblem(p Problem) string {
	if p.Code != "" {
		return fmt.Sprintf("%s:%d:%d: %s: %s", p.File, p.Line, p.Column, p.Code, strings.TrimPrefix(p.Message, p.Code+": "))
	}
	return fmt.Sprintf("%s:%d:%d: %s", p.File, p.Line, p.Column, p.Message)
}
