package term

import (
	"strings"

	"rsc.io/qr"
)

// QR renders text as a QR code with two modules per character (half blocks).
// Light modules are drawn as blocks, so it scans on dark terminals, with a
// 2-module quiet zone. Each line is prefixed with indent.
func QR(text, indent string) (string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", err
	}
	const quiet = 2
	n := code.Size
	light := func(x, y int) bool {
		if x < 0 || y < 0 || x >= n || y >= n {
			return true
		}
		return !code.Black(x, y)
	}
	var b strings.Builder
	for y := -quiet; y < n+quiet; y += 2 {
		b.WriteString(indent)
		for x := -quiet; x < n+quiet; x++ {
			top, bottom := light(x, y), light(x, y+1)
			if y+1 >= n+quiet {
				bottom = false // past the last row: leave the lower half dark
			}
			switch {
			case top && bottom:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bottom:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}
