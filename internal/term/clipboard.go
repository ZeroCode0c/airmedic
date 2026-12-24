package term

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

type clipTool struct {
	name string
	args []string
}

// clipboardTools lists the tools to try, in order, for this system.
func clipboardTools(goos string, wayland bool) []clipTool {
	switch goos {
	case "darwin":
		return []clipTool{{"pbcopy", nil}}
	case "windows":
		return []clipTool{{"clip.exe", nil}, {"clip", nil}}
	}
	var tools []clipTool
	if wayland {
		tools = append(tools, clipTool{"wl-copy", nil})
	}
	tools = append(tools,
		clipTool{"xclip", []string{"-selection", "clipboard"}},
		clipTool{"xsel", []string{"--clipboard", "--input"}},
	)
	if !wayland {
		tools = append(tools, clipTool{"wl-copy", nil})
	}
	return append(tools, clipTool{"clip.exe", nil}) // WSL
}

// ErrNoClipboard means no clipboard tool worked.
var ErrNoClipboard = errors.New("pass.copy_failed")

// Copy puts text on the clipboard with the first tool that works (no shell; the
// text goes through stdin, never the command line).
func Copy(ctx context.Context, text string) error {
	for _, t := range clipboardTools(runtime.GOOS, os.Getenv("WAYLAND_DISPLAY") != "") {
		if _, err := exec.LookPath(t.name); err != nil {
			continue
		}
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		cmd := exec.CommandContext(c, t.name, t.args...)
		cmd.Stdin = strings.NewReader(text)
		err := cmd.Run()
		cancel()
		if err == nil {
			return nil
		}
	}
	return ErrNoClipboard
}
