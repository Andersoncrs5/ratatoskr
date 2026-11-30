package observability

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
)

const (
	FormatJSON = "json"
	FormatText = "text"
)

var ErrInvalidLogFormat error = errors.New("invalid log format")

type LogConfig struct {
	Level string
	Format string
	AddSource bool
}

func NewLogger(w io.Writer, cfg LogConfig) (*slog.Logger, *slog.LevelVar, error) {
	level := new(slog.LevelVar)
	if err := SetLevel(level, cfg.Level); err != nil {
		return nil, nil, err
	}

	opts := &slog.HandlerOptions{
		Level:     level,
		AddSource: cfg.AddSource,
	}

	var h slog.Handler
	switch strings.ToLower(strings.TrimSpace(cfg.Format)) {
	case "", FormatJSON:
		h = slog.NewJSONHandler(w, opts)
	case FormatText:
		h = slog.NewTextHandler(w, opts)
	default:
		return nil, nil, fmt.Errorf("%w: %q (use %q or %q)", ErrInvalidLogFormat, cfg.Format, FormatJSON, FormatText)
	}

	return slog.New(h), level, nil
}

func SetLevel(lv *slog.LevelVar, s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		lv.Set(slog.LevelInfo)
		return nil
	}
	var l slog.Level
	if err := l.UnmarshalText([]byte(s)); err != nil {
		return fmt.Errorf("invalid log level %q: %w", s, err)
	}
	lv.Set(l)
	return nil
}

func Component(l *slog.Logger, name string) *slog.Logger {
	return l.With(slog.String("component", name))
}

func Discard() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}