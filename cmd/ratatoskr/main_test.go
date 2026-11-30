package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/Andersoncrs5/ratatoskr/internal/observability"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func noop() {}

func TestRun_Version(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), noop, []string{"--version"}, &stdout, &stderr)

	if code != exitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %s)", code, exitOK, stderr.String())
	}
	if !strings.HasPrefix(stdout.String(), "ratatoskr ") {
		t.Fatalf("unexpected version output: %q", stdout.String())
	}
}

func TestRun_Help(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), noop, []string{"-h"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("exit code = %d, want %d", code, exitOK)
	}
	if !strings.Contains(stderr.String(), "-shutdown-timeout") {
		t.Fatalf("help does not list flags: %s", stderr.String())
	}
}

func TestRun_UsageErrors(t *testing.T) {
	cases := map[string][]string{
		"unknown flag":       {"--nope"},
		"positional arg":     {"extra"},
		"invalid log format": {"--log-format", "xml"},
		"invalid log level":  {"--log-level", "loud"},
		"zero timeout":       {"--shutdown-timeout", "0s"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(context.Background(), noop, args, &stdout, &stderr); code != exitUsage {
				t.Fatalf("exit code = %d, want %d (stderr: %s)", code, exitUsage, stderr.String())
			}
		})
	}
}

func TestRun_GracefulShutdownOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var stdout, stderr bytes.Buffer
	code := run(ctx, noop, []string{"--log-format", "text"}, &stdout, &stderr)

	if code != exitOK {
		t.Fatalf("exit code = %d, want %d\n%s", code, exitOK, stderr.String())
	}
	for _, want := range []string{"starting broker", "shutdown started", "shutdown complete"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("log missing %q:\n%s", want, stderr.String())
		}
	}
}


type fakeComponent struct {
	name        string
	log         *eventLog
	runErr      error
	ignoreCtx   bool
	release     chan struct{}
	shutdownErr error
}

type eventLog struct {
	mu     sync.Mutex
	events []string
}

func (l *eventLog) add(e string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, e)
}

func (l *eventLog) list() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...)
}

func (f *fakeComponent) Name() string { return f.name }

func (f *fakeComponent) Run(ctx context.Context) error {
	if f.runErr != nil {
		return f.runErr
	}
	if f.ignoreCtx {
		<-f.release
		return nil
	}
	<-ctx.Done()
	return nil
}

func (f *fakeComponent) Shutdown(context.Context) error {
	f.log.add("shutdown:" + f.name)
	return f.shutdownErr
}

func TestServe_ShutdownInReverseOrder(t *testing.T) {
	events := &eventLog{}
	comps := []component{
		&fakeComponent{name: "storage", log: events},
		&fakeComponent{name: "partitions", log: events},
		&fakeComponent{name: "tcp", log: events},
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	stopped := false
	err := serve(ctx, func() { stopped = true }, observability.Discard(), time.Second, comps)
	if err != nil {
		t.Fatalf("serve: %v", err)
	}
	if !stopped {
		t.Error("signal handling was not restored (stopSignals not called)")
	}

	want := []string{"shutdown:tcp", "shutdown:partitions", "shutdown:storage"}
	if got := events.list(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("shutdown order = %v, want %v", got, want)
	}
}

func TestServe_ComponentFailureTriggersShutdown(t *testing.T) {
	boom := errors.New("disk on fire")
	events := &eventLog{}
	comps := []component{
		&fakeComponent{name: "storage", log: events},
		&fakeComponent{name: "tcp", log: events, runErr: boom},
	}

	err := serve(context.Background(), noop, observability.Discard(), time.Second, comps)

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want wrapping %v", err, boom)
	}
	if len(events.list()) != 2 {
		t.Fatalf("not every component was shut down: %v", events.list())
	}
}

func TestServe_ShutdownErrorsAreReported(t *testing.T) {
	flushErr := errors.New("fsync failed")
	comps := []component{
		&fakeComponent{name: "storage", log: &eventLog{}, shutdownErr: flushErr},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := serve(ctx, noop, observability.Discard(), time.Second, comps)
	if !errors.Is(err, flushErr) {
		t.Fatalf("err = %v, want wrapping %v", err, flushErr)
	}
}

func TestServe_DeadlineExceeded(t *testing.T) {
	stuck := &fakeComponent{name: "stuck", log: &eventLog{}, ignoreCtx: true, release: make(chan struct{})}
	defer close(stuck.release)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := serve(ctx, noop, observability.Discard(), 20*time.Millisecond, []component{stuck})
	if !errors.Is(err, errShutdownTimeout) {
		t.Fatalf("err = %v, want %v", err, errShutdownTimeout)
	}
}

// --- versão ------------------------------------------------------------------

func TestReadBuildInfo_PrefersLdflags(t *testing.T) {
	oldV, oldC, oldD := version, commit, date
	t.Cleanup(func() { version, commit, date = oldV, oldC, oldD })

	version, commit, date = "v1.2.3", "abc1234", "2026-11-29T00:00:00Z"
	b := readBuildInfo()

	if b.version != "v1.2.3" || b.commit != "abc1234" || b.date != "2026-11-29T00:00:00Z" {
		t.Fatalf("readBuildInfo() = %+v, want ldflags values", b)
	}
	if !strings.Contains(b.String(), "ratatoskr v1.2.3 (commit abc1234") {
		t.Fatalf("String() = %q", b.String())
	}
}