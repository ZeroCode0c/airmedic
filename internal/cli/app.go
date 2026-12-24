// Package cli is the airmedic command line. Commands get their data through Deps
// (wired to the real packages in cmd/airmedic) and render it with pure functions,
// so the output of every command can be tested without a Wi-Fi card.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"slices"
	"syscall"
	"time"

	"github.com/ZeroCode0c/airmedic/i18n"
	"github.com/ZeroCode0c/airmedic/internal/report"
	"github.com/ZeroCode0c/airmedic/internal/speedtest"
	"github.com/ZeroCode0c/airmedic/internal/term"
	"github.com/ZeroCode0c/airmedic/internal/wifi"
)

// DoctorOptions mirrors diag.Options, so this package does not depend on Collect.
type DoctorOptions struct {
	Deep, Speed bool
	OnPhase     func(phase string)
}

// MonitorOptions are the validated flags of `monitor` / `ui`.
type MonitorOptions struct {
	Port     int
	Host     string
	Interval time.Duration
	PingHost string
	Open     bool
}

// Deps is everything the commands read from or change on the system.
type Deps struct {
	WifiCurrent  func(ctx context.Context) (wifi.Info, error)
	WifiPassword func(ctx context.Context, name string) (string, error)
	WifiSecurity func(ctx context.Context, name string) string
	WifiSaved    func(ctx context.Context) ([]wifi.Saved, error)
	Copy         func(ctx context.Context, text string) error

	Speed func(ctx context.Context, onPhase func(speedtest.Phase)) (report.Speed, error)

	DNSServers  func(ctx context.Context) []string
	DNSValidate func(primary, secondary string) ([]string, error)
	DNSSet      func(ctx context.Context, servers []string) error
	DNSReset    func(ctx context.Context) error
	DNSDescribe func(server string) string

	Collect func(ctx context.Context, opt DoctorOptions) (report.Report, error)

	// Monitor runs the dashboard until ctx ends; Watch runs the live terminal view.
	Monitor func(ctx context.Context, a *App, opt MonitorOptions) error
	Watch   func(ctx context.Context, a *App, interval time.Duration) error

	ReadFile func(name string) ([]byte, error)
	Now      func() time.Time
}

// App holds the streams and the terminal state of one run.
type App struct {
	Out, Err io.Writer
	In       io.Reader
	S        term.Style // stdout colours
	SE       term.Style // stderr colours
	// Interactive: stdin and stderr are terminals (language prompt); Animate: the
	// spinner may animate on stderr; OutTTY: stdout is a terminal (watch redraw).
	Interactive, Animate, OutTTY bool
	Version                      string
	D                            Deps
}

// exitCode carries a non-zero exit status out of a command whose message was
// already printed.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit %d", int(e)) }

// NewApp builds an App on the real standard streams.
func NewApp(version string, d Deps) *App {
	a := &App{
		Out: os.Stdout, Err: os.Stderr, In: os.Stdin,
		S: term.Style{On: term.ColorEnabled(os.Stdout)}, SE: term.Style{On: term.ColorEnabled(os.Stderr)},
		Interactive: term.IsTerminal(os.Stdin) && term.IsTerminal(os.Stderr),
		Animate:     term.IsTerminal(os.Stderr),
		OutTTY:      term.IsTerminal(os.Stdout),
		Version:     version, D: d,
	}
	if a.D.ReadFile == nil {
		a.D.ReadFile = os.ReadFile
	}
	if a.D.Now == nil {
		a.D.Now = time.Now
	}
	return a
}

func (a *App) spinner(silent bool) *term.Spinner {
	return term.NewSpinner(a.Err, a.SE, a.Animate, silent)
}

func (a *App) printf(format string, args ...any) { fmt.Fprintf(a.Out, format, args...) }
func (a *App) println(args ...any)               { fmt.Fprintln(a.Out, args...) }

var keyLike = regexp.MustCompile(`^[a-z0-9_]+(\.[a-z0-9_]+)+$`)

// errorText translates errors whose message is a catalog key; others are shown as is.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if keyLike.MatchString(msg) && i18n.Has(msg) {
		return i18n.T(msg)
	}
	return msg
}

// Execute runs the CLI with args (without the program name) and returns the exit status.
func Execute(a *App, args []string) int {
	// --no-lang-prompt is accepted anywhere on the command line.
	clean := slices.DeleteFunc(slices.Clone(args), func(s string) bool { return s == "--no-lang-prompt" })
	noPrompt := len(clean) != len(args)

	code, _ := i18n.Resolve()
	i18n.SetLanguage(code)
	skip := noPrompt || len(clean) == 0 || clean[0] == "lang" ||
		slices.ContainsFunc(clean, func(s string) bool {
			return s == "-h" || s == "--help" || s == "-V" || s == "--version" || s == "--json"
		})
	if !skip {
		i18n.FirstRunPrompt(a.In, a.Err, a.Interactive)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	root := a.Root()
	root.SetArgs(clean)
	root.SetOut(a.Out)
	root.SetErr(a.Err)
	err := root.ExecuteContext(ctx)
	var ec exitCode
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ec):
		return int(ec)
	default:
		fmt.Fprintf(a.Err, "%s %s\n", a.SE.Red("✖"), errorText(err))
		return 2 // usage error: unknown command, bad flag, wrong arguments
	}
}
