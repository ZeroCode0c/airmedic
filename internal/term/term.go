// Package term is the terminal side of the CLI: colours that respect NO_COLOR and
// pipes, a spinner that only animates on a TTY, aligned label/value rows, a QR code
// in half blocks and the clipboard.
package term

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	xterm "golang.org/x/term"
)

// IsTerminal reports whether w is a terminal.
func IsTerminal(w any) bool {
	f, ok := w.(interface{ Fd() uintptr })
	return ok && xterm.IsTerminal(int(f.Fd()))
}

// ColorEnabled is false with NO_COLOR set (any value) or when w is not a terminal;
// FORCE_COLOR (non-empty, not "0") turns colour on anyway.
func ColorEnabled(w any) bool {
	if v := os.Getenv("FORCE_COLOR"); v != "" && v != "0" {
		return true
	}
	if _, set := os.LookupEnv("NO_COLOR"); set {
		return false
	}
	return IsTerminal(w)
}

// Style paints text with ANSI codes, or leaves it plain when disabled.
type Style struct{ On bool }

func (s Style) wrap(code, text string) string {
	if !s.On || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s Style) Bold(t string) string   { return s.wrap("1", t) }
func (s Style) Dim(t string) string    { return s.wrap("2", t) }
func (s Style) Red(t string) string    { return s.wrap("31", t) }
func (s Style) Green(t string) string  { return s.wrap("32", t) }
func (s Style) Yellow(t string) string { return s.wrap("33", t) }
func (s Style) Cyan(t string) string   { return s.wrap("36", t) }

// Width is the display width of s, ignoring ANSI escape sequences (one column per rune).
func Width(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			i = j + 1
			continue
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		n++
	}
	return n
}

// Pad right-pads s to width columns.
func Pad(s string, width int) string {
	if w := Width(s); w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

// Rows prints "  label  value" lines with the label column sized to the longest
// of the labels given (translated labels differ in length).
type Rows struct {
	W     io.Writer
	S     Style
	width int
}

func NewRows(w io.Writer, s Style, labels ...string) *Rows {
	r := &Rows{W: w, S: s}
	for _, l := range labels {
		if n := Width(l); n > r.width {
			r.width = n
		}
	}
	r.width += 2
	return r
}

func (r *Rows) Row(label, value string) {
	fmt.Fprintf(r.W, "  %s %s\n", r.S.Dim(Pad(label, r.width)), value)
}

// Line is the horizontal rule under titles.
func (s Style) Line() string { return s.Dim(strings.Repeat("─", 48)) }
