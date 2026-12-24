// Package execx runs system tools as a fallback data source: never through a
// shell, always with a timeout, stdin closed.
package execx

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// Run returns trimmed stdout, or "" on any failure (missing tool, non-zero exit, timeout).
func Run(ctx context.Context, timeout time.Duration, name string, args ...string) string {
	out, _ := RunErr(ctx, timeout, name, args...)
	return out
}

// RunErr is Run but reports failure with the tool's stderr.
func RunErr(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New(msg)
	}
	return out, nil
}

// Has reports whether a tool is on PATH.
func Has(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}
