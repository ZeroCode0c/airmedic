package term

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"rsc.io/qr"
)

func TestColorEnabled(t *testing.T) {
	var buf bytes.Buffer
	t.Setenv("FORCE_COLOR", "")
	t.Setenv("NO_COLOR", "")
	if ColorEnabled(&buf) {
		t.Fatal("NO_COLOR (even empty) must disable colour")
	}
	t.Setenv("FORCE_COLOR", "1")
	if !ColorEnabled(&buf) {
		t.Fatal("FORCE_COLOR must enable colour")
	}
}

func TestNonTTYBufferIsNotATerminal(t *testing.T) {
	t.Setenv("FORCE_COLOR", "")
	var buf bytes.Buffer
	if IsTerminal(&buf) || ColorEnabled(&buf) {
		t.Fatal("a buffer is not a terminal")
	}
}

func TestStyleOff(t *testing.T) {
	s := Style{}
	if s.Red("x") != "x" || s.Bold("") != "" {
		t.Fatal("disabled style must not add escapes")
	}
	if got := (Style{On: true}).Red("x"); got != "\x1b[31mx\x1b[0m" {
		t.Fatalf("got %q", got)
	}
}

func TestWidthIgnoresANSIAndCountsRunes(t *testing.T) {
	if w := Width(Style{On: true}.Green("Señal")); w != 5 {
		t.Fatalf("width %d", w)
	}
	if Pad("ñ", 3) != "ñ  " {
		t.Fatal("pad by runes")
	}
}

func TestRowsAlignOnLongestLabel(t *testing.T) {
	var buf bytes.Buffer
	r := NewRows(&buf, Style{}, "Red", "Contraseña")
	r.Row("Red", "a")
	r.Row("Contraseña", "b")
	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	a := []rune(lines[0])
	b := []rune(lines[1])
	if len(a) != len(b) {
		t.Fatalf("values not aligned:\n%q\n%q", lines[0], lines[1])
	}
}

func TestSpinnerSilentWithoutTTY(t *testing.T) {
	var buf bytes.Buffer
	sp := NewSpinner(&buf, Style{}, false, false).Start("working")
	sp.SetText("still")
	time.Sleep(10 * time.Millisecond)
	if buf.Len() != 0 {
		t.Fatalf("non-TTY spinner wrote %q", buf.String())
	}
	sp.Fail("broken")
	if buf.String() != "✖ broken\n" {
		t.Fatalf("got %q", buf.String())
	}
}

func TestSpinnerJSONSilent(t *testing.T) {
	var buf bytes.Buffer
	sp := NewSpinner(&buf, Style{}, true, true).Start("x")
	sp.Succeed("done")
	if buf.Len() != 0 {
		t.Fatalf("silent spinner wrote %q", buf.String())
	}
}

func TestSpinnerAnimatesAndClears(t *testing.T) {
	var buf safeBuf
	sp := NewSpinner(&buf, Style{}, true, false).Start("loading")
	time.Sleep(100 * time.Millisecond)
	sp.Stop()
	out := buf.String()
	if !strings.Contains(out, "loading") || !strings.HasSuffix(out, "\r\x1b[K\x1b[?25h") {
		t.Fatalf("got %q", out)
	}
	sp.Stop() // idempotent
}

// QR half blocks must decode back to the same module matrix.
func TestQRHalfBlocksRoundTrip(t *testing.T) {
	payload := `WIFI:T:WPA;S:Café;P:p;w;;`
	out, err := QR(payload, "")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := qr.Encode(payload, qr.M)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	n := code.Size + 4
	if len(lines) != (n+1)/2 {
		t.Fatalf("%d lines for %d modules", len(lines), n)
	}
	for li, line := range lines {
		runes := []rune(line)
		if len(runes) != n {
			t.Fatalf("line %d has %d columns, want %d", li, len(runes), n)
		}
		for x, r := range runes {
			top := r == '█' || r == '▀'
			bottom := r == '█' || r == '▄'
			for k, light := range []bool{top, bottom} {
				y := li*2 + k - 2
				mx := x - 2
				want := true
				if y >= code.Size+2 {
					want = false
				} else if mx >= 0 && y >= 0 && mx < code.Size && y < code.Size {
					want = !code.Black(mx, y)
				}
				if light != want {
					t.Fatalf("module (%d,%d) mismatch", mx, y)
				}
			}
		}
	}
}

func TestClipboardToolOrder(t *testing.T) {
	names := func(ts []clipTool) string {
		var s []string
		for _, t := range ts {
			s = append(s, t.name)
		}
		return strings.Join(s, ",")
	}
	if got := names(clipboardTools("linux", true)); got != "wl-copy,xclip,xsel,clip.exe" {
		t.Fatal(got)
	}
	if got := names(clipboardTools("linux", false)); got != "xclip,xsel,wl-copy,clip.exe" {
		t.Fatal(got)
	}
	if got := names(clipboardTools("darwin", false)); got != "pbcopy" {
		t.Fatal(got)
	}
}

func TestCopyWithoutToolsFails(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := Copy(t.Context(), "secret"); err != ErrNoClipboard {
		t.Fatalf("got %v", err)
	}
}
