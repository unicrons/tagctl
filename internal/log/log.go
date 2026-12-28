// Package log provides a simple leveled logger for tagctl.
//
// Everything is written to stderr so stdout stays reserved for command
// output and can be piped safely.
package log

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/term"
)

// Level represents a log level.
type Level int

const (
	// LevelError only shows error messages.
	LevelError Level = iota
	// LevelInfo shows info and error messages.
	LevelInfo
	// LevelDebug shows debug, info, and error messages.
	LevelDebug
)

// ANSI color codes
const (
	colorReset   = "\033[0m"
	colorRed     = "\033[31m"
	colorCyan    = "\033[36m"
	colorMagenta = "\033[35m"
)

// isTerminal reports whether w is a terminal; tests replace it.
var isTerminal = func(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// IsTerminal reports whether w is a terminal.
func IsTerminal(w io.Writer) bool {
	return isTerminal(w)
}

// UseColor reports whether ANSI colour may be written to w: only to a
// terminal, and never when NO_COLOR is set to a non-empty value.
func UseColor(w io.Writer) bool {
	return os.Getenv("NO_COLOR") == "" && isTerminal(w)
}

// LineHolder is a terminal element that owns the current line, such as a
// spinner. Suspend clears the line, runs fn, then redraws the element.
type LineHolder interface {
	Suspend(fn func())
}

var (
	mu           sync.Mutex
	currentLevel           = LevelError
	out          io.Writer = os.Stderr
	holder       LineHolder
)

// SetLevel sets the global log level.
func SetLevel(level Level) {
	mu.Lock()
	defer mu.Unlock()
	currentLevel = level
}

// SetLevelFromString sets the log level from a string (error, info, debug).
// An unknown level is an error and leaves the current level untouched.
func SetLevelFromString(level string) error {
	switch strings.ToLower(level) {
	case "error":
		SetLevel(LevelError)
	case "info":
		SetLevel(LevelInfo)
	case "debug":
		SetLevel(LevelDebug)
	default:
		return fmt.Errorf("invalid log level %q (valid: error, info, debug)", level)
	}
	return nil
}

// GetLevel returns the current log level.
func GetLevel() Level {
	mu.Lock()
	defer mu.Unlock()
	return currentLevel
}

// SetOutput redirects log output. Defaults to stderr.
func SetOutput(w io.Writer) {
	mu.Lock()
	defer mu.Unlock()
	out = w
}

// SetLineHolder registers the element that owns the terminal line, or nil to
// release it. While one is set, every log line is written through its Suspend.
func SetLineHolder(h LineHolder) {
	mu.Lock()
	defer mu.Unlock()
	holder = h
}

// Error logs an error message (always shown).
func Error(format string, args ...interface{}) {
	write(LevelError, colorRed, "[ERROR]", format, args...)
}

// Info logs an info message (shown at INFO and DEBUG levels).
func Info(format string, args ...interface{}) {
	write(LevelInfo, colorCyan, "[INFO] ", format, args...)
}

// Debug logs a debug message (shown only at DEBUG level).
func Debug(format string, args ...interface{}) {
	write(LevelDebug, colorMagenta, "[DEBUG]", format, args...)
}

func write(level Level, color, tag, format string, args ...interface{}) {
	// Lock order: log.mu, then the holder's own lock inside Suspend. A holder must never log while holding its lock.
	mu.Lock()
	defer mu.Unlock()

	if currentLevel < level {
		return
	}

	if UseColor(out) {
		tag = color + tag + colorReset
	}
	line := fmt.Sprintf("%s %s\n", tag, Printable(fmt.Sprintf(format, oneLine(args)...)))
	emit := func() { fmt.Fprint(out, line) }

	if holder != nil {
		holder.Suspend(emit)
		return
	}
	emit()
}

// Printable replaces control and format characters, so a cloud value or
// error written to a terminal cannot drive it through escape sequences or
// reorder what it shows (bidi overrides, zero-width characters). Line breaks
// and tabs stay. A line that would start with "::" gets its first ':'
// replaced: GitHub Actions reads such a line on stdout or stderr as a
// workflow command (::error::, ::add-mask::, ::stop-commands::).
func Printable(s string) string {
	mapped := strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || Hidden(r) {
			return '?'
		}
		return r
	}, s)
	lines := strings.Split(mapped, "\n")
	for i, line := range lines {
		lines[i] = NoCommand(line)
	}
	return strings.Join(lines, "\n")
}

// Hidden reports whether a character changes how text around it shows
// without showing itself: format characters (bidi overrides and isolates,
// zero-width spaces and joiners) and the line and paragraph separators.
func Hidden(r rune) bool {
	return unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}

// NoCommand replaces the first ':' of a line that, leading whitespace aside,
// starts with "::", so GitHub Actions does not run it as a workflow command.
func NoCommand(line string) string {
	trimmed := strings.TrimLeft(line, " \t")
	if !strings.HasPrefix(trimmed, "::") {
		return line
	}
	return line[:len(line)-len(trimmed)] + "?" + trimmed[1:]
}

// oneLine turns the line breaks of string, error and Stringer arguments into
// spaces, so a value from a cloud account cannot start a forged log line;
// only the format string decides where lines break.
func oneLine(args []any) []any {
	flat := func(s string) string {
		return strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s)
	}
	out := make([]any, len(args))
	for i, arg := range args {
		switch v := arg.(type) {
		case string:
			out[i] = flat(v)
		case error:
			out[i] = flat(v.Error())
		case fmt.Stringer:
			out[i] = flat(v.String())
		default:
			out[i] = arg
		}
	}
	return out
}
