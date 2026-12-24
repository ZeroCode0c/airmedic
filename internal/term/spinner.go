package term

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// Spinner shows progress on stderr. It animates only when Animate is true (a TTY);
// otherwise it prints nothing until a final Succeed/Fail/Warn line.
type Spinner struct {
	w       io.Writer
	s       Style
	animate bool
	silent  bool

	mu      sync.Mutex
	text    string
	stop    chan struct{}
	done    chan struct{}
	running bool
}

var frames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// NewSpinner: animate is normally IsTerminal(w); silent suppresses everything (--json).
func NewSpinner(w io.Writer, s Style, animate, silent bool) *Spinner {
	return &Spinner{w: w, s: s, animate: animate && !silent, silent: silent}
}

func (sp *Spinner) Start(text string) *Spinner {
	sp.mu.Lock()
	sp.text = text
	if !sp.animate || sp.running {
		sp.mu.Unlock()
		return sp
	}
	sp.running = true
	sp.stop, sp.done = make(chan struct{}), make(chan struct{})
	sp.mu.Unlock()
	go sp.loop()
	return sp
}

func (sp *Spinner) loop() {
	defer close(sp.done)
	t := time.NewTicker(80 * time.Millisecond)
	defer t.Stop()
	fmt.Fprint(sp.w, "\x1b[?25l")
	for i := 0; ; i++ {
		sp.mu.Lock()
		text := sp.text
		sp.mu.Unlock()
		fmt.Fprintf(sp.w, "\r%s %s\x1b[K", sp.s.Cyan(frames[i%len(frames)]), text)
		select {
		case <-sp.stop:
			fmt.Fprint(sp.w, "\r\x1b[K\x1b[?25h")
			return
		case <-t.C:
		}
	}
}

// SetText changes the message while it runs.
func (sp *Spinner) SetText(text string) {
	sp.mu.Lock()
	sp.text = text
	sp.mu.Unlock()
}

// Stop clears the spinner line.
func (sp *Spinner) Stop() {
	sp.mu.Lock()
	running := sp.running
	sp.running = false
	sp.mu.Unlock()
	if running {
		close(sp.stop)
		<-sp.done
	}
}

func (sp *Spinner) finish(symbol, text string) {
	sp.Stop()
	if !sp.silent {
		fmt.Fprintf(sp.w, "%s %s\n", symbol, text)
	}
}

func (sp *Spinner) Succeed(text string) { sp.finish(sp.s.Green("✔"), text) }
func (sp *Spinner) Fail(text string)    { sp.finish(sp.s.Red("✖"), text) }
func (sp *Spinner) Warn(text string)    { sp.finish(sp.s.Yellow("⚠"), text) }
