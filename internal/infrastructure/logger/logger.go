// Package logger provides a unified structured logging foundation for DeltaScope surfaces.
package logger

import (
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"

	"gopkg.in/natefinch/lumberjack.v2"
)

// Config configures structured logger creation.
type Config struct {
	Level    string        // debug, info, warn, error — default "info"
	Format   string        // json, text — default "json"
	Output   string        // stderr, stdout, file — default "stderr"
	FilePath string        // required when Output is "file"
	Rotate   *RotateConfig // optional rotation; nil means plain append
}

// RotateConfig configures log file rotation via lumberjack.
// All fields use sensible defaults when zero.
type RotateConfig struct {
	Enabled    bool
	MaxSizeMB  int   // default 100
	MaxBackups int   // default 3
	MaxAgeDays int   // default 30
	Compress   *bool // nil defaults to true; set explicitly to false to disable
}

// NewLogger creates a configured *slog.Logger for the given surface.
// Surface must be "server" or "mcp". When surface is "mcp" and Output is "stdout",
// NewLogger returns an error to prevent stdout log pollution that would break MCP stdio.
func NewLogger(cfg Config, surface string) (*slog.Logger, error) {
	l, _, err := NewLoggerWithCloser(cfg, surface)
	return l, err
}

// NewLoggerWithCloser is NewLogger plus a close hook for a file-backed logger.
// The hook is a no-op for stderr/stdout; callers that write to a file must call it.
func NewLoggerWithCloser(cfg Config, surface string) (*slog.Logger, func() error, error) {
	if surface != "server" && surface != "mcp" {
		return nil, nil, fmt.Errorf("logger: unsupported surface %q", surface)
	}

	level, err := parseLevel(cfg.Level)
	if err != nil {
		return nil, nil, err
	}

	handlerOpts := &slog.HandlerOptions{Level: level}

	writer, closeFn, err := writerForOutput(cfg, surface)
	if err != nil {
		return nil, nil, err
	}

	handler, err := handlerForFormat(cfg.Format, writer, handlerOpts)
	if err != nil {
		_ = closeFn()
		return nil, nil, err
	}

	return slog.New(handler), closeFn, nil
}

// NewStdLogger bridges a *slog.Logger to a *log.Logger for legacy consumers.
// If sl is nil, it returns a logger that writes to os.Stderr at info level using a JSON handler.
func NewStdLogger(sl *slog.Logger) *log.Logger {
	if sl == nil {
		h := slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})
		return slog.NewLogLogger(h, slog.LevelInfo)
	}
	return slog.NewLogLogger(sl.Handler(), slog.LevelInfo)
}

func parseLevel(s string) (slog.Level, error) {
	switch s {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("logger: invalid level %q (valid: debug, info, warn, error)", s)
	}
}

func handlerForFormat(format string, w io.Writer, opts *slog.HandlerOptions) (slog.Handler, error) {
	switch format {
	case "", "json":
		return slog.NewJSONHandler(w, opts), nil
	case "text":
		return slog.NewTextHandler(w, opts), nil
	default:
		return nil, fmt.Errorf("logger: invalid format %q (valid: json, text)", format)
	}
}

func writerForOutput(cfg Config, surface string) (io.Writer, func() error, error) {
	noClose := func() error { return nil }
	switch cfg.Output {
	case "", "stderr":
		if cfg.Rotate != nil && cfg.Rotate.Enabled {
			return nil, nil, fmt.Errorf("logger: rotation requires output=file, got output=%q", cfg.Output)
		}
		return os.Stderr, noClose, nil
	case "stdout":
		if surface == "mcp" {
			return nil, nil, fmt.Errorf("logger: output=stdout is forbidden for surface %q to protect MCP stdio protocol", surface)
		}
		if cfg.Rotate != nil && cfg.Rotate.Enabled {
			return nil, nil, fmt.Errorf("logger: rotation requires output=file, got output=%q", cfg.Output)
		}
		return os.Stdout, noClose, nil
	case "file":
		if cfg.FilePath == "" {
			return nil, nil, fmt.Errorf("logger: file_path is required when output=file")
		}
		dir := filepath.Dir(cfg.FilePath)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, nil, fmt.Errorf("logger: create log directory %q: %w", dir, err)
		}
		if cfg.Rotate != nil && cfg.Rotate.Enabled {
			if err := validateRotateConfig(cfg.Rotate); err != nil {
				return nil, nil, err
			}
			l := &lumberjack.Logger{
				Filename:   cfg.FilePath,
				MaxSize:    rotateField(cfg.Rotate.MaxSizeMB, 100),
				MaxBackups: rotateField(cfg.Rotate.MaxBackups, 3),
				MaxAge:     rotateField(cfg.Rotate.MaxAgeDays, 30),
				Compress:   rotateBoolField(cfg.Rotate.Compress, true),
			}
			return l, l.Close, nil
		}
		f, err := os.OpenFile(cfg.FilePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, nil, fmt.Errorf("logger: open log file %q: %w", cfg.FilePath, err)
		}
		return f, f.Close, nil
	default:
		return nil, nil, fmt.Errorf("logger: invalid output %q (valid: stderr, stdout, file)", cfg.Output)
	}
}

func validateRotateConfig(rc *RotateConfig) error {
	if rc.MaxSizeMB < 0 {
		return fmt.Errorf("logger: max_size_mb must be positive, got %d", rc.MaxSizeMB)
	}
	if rc.MaxBackups < 0 {
		return fmt.Errorf("logger: max_backups must be non-negative, got %d", rc.MaxBackups)
	}
	if rc.MaxAgeDays < 0 {
		return fmt.Errorf("logger: max_age_days must be non-negative, got %d", rc.MaxAgeDays)
	}
	return nil
}

func rotateField(val, def int) int {
	if val <= 0 {
		return def
	}
	return val
}

func rotateBoolField(val *bool, def bool) bool {
	if val == nil {
		return def
	}
	return *val
}
