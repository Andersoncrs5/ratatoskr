package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/Andersoncrs5/ratatoskr/internal/observability"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

const defaultShutdownTimeout = 30 * time.Second

var errShutdownTimeout = errors.New("shutdown deadline exceeded")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, stop, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
func run(ctx context.Context, stopSignals func(), args []string, stdout, stderr io.Writer) int {
	opts, err := parseFlags(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		return exitUsage
	}

	bi := readBuildInfo()
	if opts.showVersion {
		_, _ = fmt.Fprintln(stdout, bi)
		return exitOK
	}

	logger, _, err := observability.NewLogger(stderr, observability.LogConfig{
		Level:  opts.logLevel,
		Format: opts.logFormat,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "ratatoskr: %v\n", err)
		return exitUsage
	}
	logger = logger.With(slog.String("service", "ratatoskr"))

	logger.Info("starting broker",
		slog.String("version", bi.version),
		slog.String("commit", bi.commit),
		slog.String("go", runtime.Version()),
		slog.Int("gomaxprocs", runtime.GOMAXPROCS(0)),
	)

	var components []component

	if err := serve(ctx, stopSignals, logger, opts.shutdownTimeout, components); err != nil {
		logger.Error("broker stopped with error", slog.Any("error", err))
		return exitError
	}
	logger.Info("shutdown complete")
	return exitOK
}

// -----------------------------------------------------------------------------
// Flags
// -----------------------------------------------------------------------------

type options struct {
	logLevel        string
	logFormat       string
	shutdownTimeout time.Duration
	showVersion     bool
}

func parseFlags(args []string, stderr io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("ratatoskr", flag.ContinueOnError)
	fs.SetOutput(stderr)

	fs.StringVar(&o.logLevel, "log-level", "info", "nível de log: debug, info, warn, error")
	fs.StringVar(&o.logFormat, "log-format", observability.FormatJSON, "formato de log: json ou text")
	fs.DurationVar(&o.shutdownTimeout, "shutdown-timeout", defaultShutdownTimeout, "prazo máximo do graceful shutdown")
	fs.BoolVar(&o.showVersion, "version", false, "mostra a versão e sai")

	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		err := fmt.Errorf("unexpected arguments: %v", fs.Args())
		_, _ = fmt.Fprintln(stderr, "ratatoskr:", err)
		return o, err
	}
	if o.shutdownTimeout <= 0 {
		err := fmt.Errorf("-shutdown-timeout must be > 0, got %s", o.shutdownTimeout)
		_, _ = fmt.Fprintln(stderr, "ratatoskr:", err)
		return o, err
	}
	return o, nil
}

type component interface {
	Name() string
	Run(ctx context.Context) error
	Shutdown(ctx context.Context) error
}

func serve(ctx context.Context, stopSignals func(), logger *slog.Logger, timeout time.Duration, components []component) error {
	g, gctx := errgroup.WithContext(ctx)
	for _, c := range components {
		g.Go(func() error {
			if err := c.Run(gctx); err != nil {
				return fmt.Errorf("%s: %w", c.Name(), err)
			}
			return nil
		})
	}

	logger.Info("broker started", slog.Int("components", len(components)))

	<-gctx.Done()
	stopSignals()

	reason := "signal received"
	if ctx.Err() == nil {
		reason = "component failed"
	}
	logger.Info("shutdown started", slog.String("reason", reason), slog.Duration("timeout", timeout))

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()

	var errs []error
	for i := len(components) - 1; i >= 0; i-- {
		c := components[i]
		start := time.Now()
		err := c.Shutdown(shutdownCtx)
		logger.Info("component stopped",
			slog.String("component", c.Name()),
			slog.Duration("took", time.Since(start)),
			slog.Any("error", err),
		)
		if err != nil {
			errs = append(errs, fmt.Errorf("shutdown %s: %w", c.Name(), err))
		}
	}

	waitErr := make(chan error, 1)
	go func() { waitErr <- g.Wait() }()

	select {
	case err := <-waitErr:
		if err != nil {
			errs = append([]error{err}, errs...)
		}
	case <-shutdownCtx.Done():
		errs = append(errs, errShutdownTimeout)
	}

	return errors.Join(errs...)
}

type buildInfo struct {
	version string
	commit  string
	date    string
}

func (b buildInfo) String() string {
	return fmt.Sprintf("ratatoskr %s (commit %s, built %s, %s %s/%s)",
		b.version, b.commit, b.date, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}

func readBuildInfo() buildInfo {
	b := buildInfo{version: version, commit: commit, date: date}

	info, ok := debug.ReadBuildInfo()
	if !ok {
		return b
	}
	if b.version == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
		b.version = info.Main.Version
	}

	var revision, vcsTime string
	var modified bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.time":
			vcsTime = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if b.commit == "none" && revision != "" {
		b.commit = revision[:min(7, len(revision))]
		if modified {
			b.commit += "-dirty"
		}
	}
	if b.date == "unknown" && vcsTime != "" {
		b.date = vcsTime
	}
	return b
}