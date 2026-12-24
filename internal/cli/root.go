package cli

import (
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/ZeroCode0c/airmedic/i18n"
)

var T = i18n.T

// Root builds the command tree; texts are translated when it is built.
func (a *App) Root() *cobra.Command {
	root := &cobra.Command{
		Use:           "airmedic",
		Short:         T("cli.description"),
		Version:       a.Version,
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetHelpCommand(&cobra.Command{Hidden: true})
	root.PersistentFlags().BoolP("help", "h", false, T("cli.help"))
	root.Flags().BoolP("version", "V", false, T("cli.version"))
	root.SetVersionTemplate("{{.Version}}\n")
	root.SetHelpTemplate(root.HelpTemplate() + "\n" + T("cli.help_footer") + "\n")
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		return fmt.Errorf("%w\n%s", err, c.UsageString())
	})

	run := func(f func(c *cobra.Command, args []string) error) func(*cobra.Command, []string) error { return f }

	pass := &cobra.Command{Use: "pass [network]", Short: T("cli.pass"), Args: cobra.MaximumNArgs(1)}
	copyFlag := pass.Flags().BoolP("copy", "c", false, T("cli.opt.copy"))
	pass.RunE = run(func(c *cobra.Command, args []string) error { return a.pass(c.Context(), first(args), *copyFlag) })

	qr := &cobra.Command{Use: "qr [network]", Short: T("cli.qr"), Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error { return a.qr(c.Context(), first(args)) }}

	list := &cobra.Command{Use: "list", Short: T("cli.list"), Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error { return a.list(c.Context()) }}
	sig := &cobra.Command{Use: "signal", Short: T("cli.signal"), Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error { return a.signal(c.Context()) }}
	speed := &cobra.Command{Use: "speed", Short: T("cli.speed"), Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error { return a.speed(c.Context()) }}

	dns := &cobra.Command{Use: "dns", Short: T("cli.dns"), Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error { return a.dnsShow(c.Context()) }}
	dns.AddCommand(
		&cobra.Command{Use: "show", Short: T("cli.dns.show"), Args: cobra.NoArgs,
			RunE: func(c *cobra.Command, _ []string) error { return a.dnsShow(c.Context()) }},
		&cobra.Command{Use: "set <primary> [secondary]", Short: T("cli.dns.set"), Args: cobra.RangeArgs(1, 2),
			RunE: func(c *cobra.Command, args []string) error {
				secondary := ""
				if len(args) > 1 {
					secondary = args[1]
				}
				return a.dnsSet(c.Context(), args[0], secondary)
			}},
		&cobra.Command{Use: "fix", Short: T("cli.dns.fix"), Args: cobra.NoArgs,
			RunE: func(c *cobra.Command, _ []string) error {
				return a.dnsApply(c.Context(), []string{"1.1.1.1", "1.0.0.1"})
			}},
		&cobra.Command{Use: "reset", Short: T("cli.dns.reset"), Args: cobra.NoArgs,
			RunE: func(c *cobra.Command, _ []string) error { return a.dnsReset(c.Context()) }},
	)

	doctor := &cobra.Command{Use: "doctor", Short: T("cli.doctor"), Args: cobra.NoArgs}
	noSpeed := doctor.Flags().Bool("no-speed", false, T("cli.opt.no_speed"))
	deep := doctor.Flags().Bool("deep", false, T("cli.opt.deep"))
	asJSON := doctor.Flags().Bool("json", false, T("cli.opt.json"))
	compareWith := doctor.Flags().String("compare", "", T("cli.opt.compare"))
	doctor.RunE = func(c *cobra.Command, _ []string) error {
		return a.doctor(c.Context(), doctorFlags{speed: !*noSpeed, deep: *deep, json: *asJSON, compare: *compareWith})
	}

	caps := &cobra.Command{Use: "capabilities", Short: T("cli.capabilities"), Args: cobra.NoArgs}
	capsJSON := caps.Flags().Bool("json", false, T("cli.opt.json_out"))
	caps.RunE = func(c *cobra.Command, _ []string) error { return a.capabilities(c.Context(), *capsJSON) }

	analyze := &cobra.Command{Use: "analyze <report.json>", Short: T("cli.analyze"), Args: cobra.ExactArgs(1)}
	analyzeJSON := analyze.Flags().Bool("json", false, T("cli.opt.json_out"))
	analyze.RunE = func(_ *cobra.Command, args []string) error { return a.analyze(args[0], *analyzeJSON) }

	compare := &cobra.Command{Use: "compare <before.json> <after.json>", Short: T("cli.compare"), Args: cobra.ExactArgs(2)}
	compareJSON := compare.Flags().Bool("json", false, T("cli.opt.json_out"))
	compare.RunE = func(_ *cobra.Command, args []string) error { return a.compareFiles(args[0], args[1], *compareJSON) }

	explain := &cobra.Command{Use: "explain [code]", Short: T("cli.explain"), Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error { return a.explain(first(args)) }}

	root.AddCommand(pass, qr, list, sig, speed, dns, doctor, caps, analyze, compare, explain)

	for _, name := range []string{"monitor", "ui"} {
		short := T("cli.monitor")
		if name == "ui" {
			short = T("cli.ui")
		}
		m := &cobra.Command{Use: name, Short: short, Args: cobra.NoArgs}
		port := m.Flags().StringP("port", "p", "3142", T("cli.opt.port"))
		interval := m.Flags().StringP("interval", "i", "5", T("cli.opt.interval"))
		host := m.Flags().String("host", "127.0.0.1", T("cli.opt.host"))
		pingHost := m.Flags().String("ping-host", "1.1.1.1", T("cli.opt.ping_host"))
		noOpen := m.Flags().Bool("no-open", false, T("cli.opt.no_open"))
		m.RunE = func(c *cobra.Command, _ []string) error {
			p, err := parsePositiveInt(*port, 1, 65535)
			if err != nil {
				fmt.Fprintln(a.Err, a.SE.Red("  "+T("monitor.bad_port", "value", *port)))
				return exitCode(2)
			}
			iv, err := parsePositiveInt(*interval, 1, 3600)
			if err != nil {
				fmt.Fprintln(a.Err, a.SE.Red("  "+T("monitor.bad_interval", "value", *interval)))
				return exitCode(2)
			}
			h := *host
			if h == "" {
				h = "127.0.0.1"
			}
			return a.D.Monitor(c.Context(), a, MonitorOptions{Port: p, Host: h, Interval: time.Duration(iv) * time.Second,
				PingHost: *pingHost, Open: !*noOpen})
		}
		root.AddCommand(m)
	}

	watch := &cobra.Command{Use: "watch", Short: T("cli.watch"), Args: cobra.NoArgs}
	watchInterval := watch.Flags().StringP("interval", "i", "2", T("cli.opt.watch_interval"))
	watch.RunE = func(c *cobra.Command, _ []string) error {
		iv, err := parsePositiveInt(*watchInterval, 1, 3600)
		if err != nil {
			fmt.Fprintln(a.Err, a.SE.Red("  "+T("monitor.bad_interval", "value", *watchInterval)))
			return exitCode(2)
		}
		return a.D.Watch(c.Context(), a, time.Duration(iv)*time.Second)
	}

	lang := &cobra.Command{Use: "lang [code]", Short: T("cli.lang"), Args: cobra.MaximumNArgs(1)}
	reset := lang.Flags().Bool("reset", false, T("cli.opt.reset"))
	lang.RunE = func(_ *cobra.Command, args []string) error { return a.lang(first(args), *reset) }

	root.AddCommand(watch, lang)
	return root
}

func first(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

// parsePositiveInt accepts whole numbers in [min, max] only ("5", not "5s" or "1e3").
func parsePositiveInt(value string, min, max int) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n < min || n > max {
		return 0, strconv.ErrRange
	}
	return n, nil
}
