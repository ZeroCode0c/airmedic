package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ZeroCode0c/airmedic/internal/alerts"
	"github.com/ZeroCode0c/airmedic/internal/monitor"
	"github.com/ZeroCode0c/airmedic/internal/server"
	"github.com/ZeroCode0c/airmedic/internal/store"
	"github.com/ZeroCode0c/airmedic/webui"
)

// MonitorEnv is what the dashboard needs from the system.
type MonitorEnv struct {
	Server  server.Deps
	Monitor monitor.Deps
	Token   func() string // AIRMEDIC_TOKEN or a random one
	Open    func(url string)
}

// OpenBrowser opens url with the system handler, without a shell.
func OpenBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}

// dashboardURLs: the link printed for the browser (with the token) and the API base.
func dashboardURLs(host string, port int, token string) (link, base string) {
	shown := host
	switch {
	case strings.Contains(host, ":"):
		shown = "[" + host + "]"
	case host == "0.0.0.0" || host == "":
		shown = "127.0.0.1"
	}
	base = "http://" + net.JoinHostPort(strings.Trim(shown, "[]"), strconv.Itoa(port))
	return base + "/auth?token=" + token, base
}

// RunMonitor returns the `monitor` command bound to env.
func RunMonitor(env MonitorEnv) func(ctx context.Context, a *App, opt MonitorOptions) error {
	return func(ctx context.Context, a *App, opt MonitorOptions) error {
		sp := a.spinner(false).Start(T("monitor.starting"))
		m, err := monitor.New(opt.Interval, opt.PingHost, env.Monitor)
		if err != nil {
			sp.Fail(errorText(err))
			return exitCode(2)
		}
		m.Load(store.LoadHistory(time.Now()))
		cfg := alerts.Load()
		alerter := alerts.New(alerts.DefaultNotifier())
		m.OnData(func(p monitor.Point, _ monitor.Totals) { alerter.Check(cfg, p.BW, p.Lat, time.Now()) })

		deps := env.Server
		deps.AlertLog = alerter.Log
		if deps.SaveAlerts == nil {
			deps.SaveAlerts = alerts.Save
		}
		token := env.Token()
		srv := server.New(server.Options{Monitor: m, Alerts: cfg, Token: token, Host: opt.Host, Port: opt.Port,
			Static: webui.Dist(), Deps: deps})

		ln, err := net.Listen("tcp", net.JoinHostPort(opt.Host, strconv.Itoa(opt.Port)))
		if err != nil {
			if errors.Is(err, syscall.EADDRINUSE) {
				sp.Fail(T("monitor.port_in_use", "port", opt.Port))
			} else {
				sp.Fail(errorText(err))
			}
			return exitCode(1)
		}
		persist := func() {
			if err := store.SaveHistory(m.History(), time.Now()); err != nil {
				fmt.Fprintln(a.Err, a.SE.Yellow("  "+T("monitor.save_failed", "error", errorText(err))))
			}
		}

		m.Start(ctx)
		go m.Sample(ctx)
		served := make(chan error, 1)
		go func() { served <- srv.Serve(ln) }()
		sp.Stop()

		link, base := dashboardURLs(opt.Host, opt.Port, token)
		L := []string{T("monitor.dashboard"), "API", T("monitor.interval"), T("monitor.storage")}
		rows := newRowsFor(a, L...)
		a.printf("\n  %s %s\n\n", a.S.Bold(a.S.Cyan("airmedic monitor")), a.S.Dim("— "+T("monitor.subtitle")))
		rows.Row(L[0], a.S.Bold(link))
		rows.Row(L[1], base+"/api/status "+a.S.Dim("(Authorization: Bearer "+token+")"))
		rows.Row(L[2], T("monitor.every", "n", int(opt.Interval/time.Second)))
		rows.Row(L[3], store.HistoryPath())
		if !server.IsLoopback(opt.Host) {
			a.printf("\n%s\n", a.S.Yellow("  ⚠ "+T("monitor.exposed", "host", opt.Host)))
		}
		a.printf("\n  %s\n\n", a.S.Dim(T("common.ctrl_c")))
		if opt.Open && env.Open != nil {
			env.Open(link)
		}

		save := time.NewTicker(time.Minute)
		defer save.Stop()
		for {
			select {
			case <-save.C:
				persist()
			case err := <-served:
				m.Stop()
				persist()
				if err != nil && !errors.Is(err, http.ErrServerClosed) {
					fmt.Fprintln(a.Err, a.SE.Red("  "+errorText(err)))
					return exitCode(1)
				}
				return nil
			case <-ctx.Done():
				a.printf("\n  %s\n", a.S.Dim(T("monitor.stopping")))
				m.Stop()
				persist()
				shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = srv.Shutdown(shut) // SSE streams end when their request contexts are cancelled
				cancel()
				_ = srv.Close()
				return nil
			}
		}
	}
}
