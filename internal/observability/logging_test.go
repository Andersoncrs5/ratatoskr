package observability_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/Andersoncrs5/ratatoskr/internal/observability"
)

func TestNewLogger_JSONIsDefault(t *testing.T) {
	var buf bytes.Buffer
	log, _, err := observability.NewLogger(&buf, observability.LogConfig{})
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}

	log.Info("segment rolled", slog.String("topic", "orders"), slog.Int64("base_offset", 52341))

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, buf.String())
	}
	if entry["msg"] != "segment rolled" {
		t.Errorf("msg = %v", entry["msg"])
	}
	if entry["topic"] != "orders" {
		t.Errorf("topic = %v", entry["topic"])
	}
	if entry["base_offset"] != float64(52341) {
		t.Errorf("base_offset = %v", entry["base_offset"])
	}
}

func TestNewLogger_TextFormat(t *testing.T) {
	var buf bytes.Buffer
	log, _, err := observability.NewLogger(&buf, observability.LogConfig{Format: "TEXT"})
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}

	log.Info("broker started", slog.Int("port", 9092))

	out := buf.String()
	if !strings.Contains(out, `msg="broker started"`) || !strings.Contains(out, "port=9092") {
		t.Fatalf("unexpected text output: %s", out)
	}
}

func TestNewLogger_InvalidFormat(t *testing.T) {
	_, _, err := observability.NewLogger(&bytes.Buffer{}, observability.LogConfig{Format: "xml"})
	if !errors.Is(err, observability.ErrInvalidLogFormat) {
		t.Fatalf("err = %v, want ErrInvalidLogFormat", err)
	}
}

func TestNewLogger_InvalidLevel(t *testing.T) {
	_, _, err := observability.NewLogger(&bytes.Buffer{}, observability.LogConfig{Level: "verbose"})
	if err == nil {
		t.Fatal("expected error for invalid level")
	}
}

func TestNewLogger_LevelFilteringAndRuntimeChange(t *testing.T) {
	var buf bytes.Buffer
	log, level, err := observability.NewLogger(&buf, observability.LogConfig{Level: "warn"})
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}

	log.Info("should be filtered")
	if buf.Len() != 0 {
		t.Fatalf("info logged at warn level: %s", buf.String())
	}

	if err := observability.SetLevel(level, "debug"); err != nil {
		t.Fatalf("SetLevel: %v", err)
	}
	log.Debug("now visible")
	if !strings.Contains(buf.String(), "now visible") {
		t.Fatalf("debug not logged after level change: %s", buf.String())
	}
}

func TestComponent(t *testing.T) {
	var buf bytes.Buffer
	log, _, err := observability.NewLogger(&buf, observability.LogConfig{})
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}

	observability.Component(log, "storage").Info("opened")

	if !strings.Contains(buf.String(), `"component":"storage"`) {
		t.Fatalf("component attribute missing: %s", buf.String())
	}
}

func TestDiscard(t *testing.T) {
	observability.Discard().Error("ignored", slog.String("k", "v"))
}