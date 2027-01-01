// Package httpapi exposes the HTTP adapter for DeltaScope.
package httpapi

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Fanduzi/DeltaScope/internal/infrastructure/logger"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/runtimeconfig"
	publicapi "github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

// LoggingFlagSet holds parsed logging flag values for HTTP server startup.
type LoggingFlagSet struct {
	Level      string
	Format     string
	Output     string
	File       string
	Rotate     bool
	MaxMB      int
	MaxBackups int
	MaxAge     int
	Compress   bool
}

// Run parses HTTP server CLI flags and serves the DeltaScope HTTP service.
// It returns the process exit code.
func Run(args []string, stdout, stderr io.Writer, version string) int {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}

	fs := flag.NewFlagSet("deltascope-server", flag.ContinueOnError)
	fs.SetOutput(stderr)

	listen := fs.String("listen", "127.0.0.1:8083", "HTTP listen address")
	configPath := fs.String("config", "", "path to YAML policy config")
	showVersion := fs.Bool("version", false, "print the DeltaScope server build version")
	rateLimitEnabled := fs.Bool("rate-limit-enabled", false, "enable rate limiting middleware")
	rateLimitRPS := fs.Float64("rate-limit-rps", 5, "rate limit requests per second")
	rateLimitBurst := fs.Int("rate-limit-burst", 10, "rate limit burst size")
	rateLimitKey := fs.String("rate-limit-key", "api-key", "rate limit key strategy: api-key or ip")
	rateLimitAllowPaths := fs.String("rate-limit-allow-paths", "/healthz,/readyz,/version,/metrics", "comma-separated paths that bypass rate limiting")
	metricsEnabled := fs.Bool("metrics-enabled", true, "enable Prometheus metrics endpoint at /metrics")
	trustedProxies := fs.String("trusted-proxies", "", "comma-separated trusted proxy CIDRs for client IP extraction; empty means trust no proxies")
	logLevel := fs.String("log-level", "info", "log verbosity: debug, info, warn, error")
	logFormat := fs.String("log-format", "json", "log format: json, text")
	logOutput := fs.String("log-output", "stderr", "log destination: stderr, stdout, file")
	logFile := fs.String("log-file", "", "log file path (required when --log-output=file)")
	logRotate := fs.Bool("log-rotate", false, "enable log file rotation (requires --log-output=file)")
	logMaxSizeMB := fs.Int("log-max-size-mb", 100, "max log file size in MB before rotation")
	logMaxBackups := fs.Int("log-max-backups", 3, "max number of rotated log files to retain")
	logMaxAgeDays := fs.Int("log-max-age-days", 30, "max number of days to retain rotated log files")
	logCompress := fs.Bool("log-compress", true, "compress rotated log files")
	runtimeConfigPath := fs.String("runtime-config", "", "path to DeltaScope runtime config YAML")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	resolvedVersion := resolveRunVersion(version)
	if *showVersion {
		_, _ = fmt.Fprintln(stdout, resolvedVersion)
		return 0
	}

	proxies := ParseCSV(*trustedProxies)
	gin.SetMode(gin.ReleaseMode)

	runtimeCfg, err := runtimeconfig.Load(*runtimeConfigPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "load runtime config: %v\n", err)
		return 2
	}

	if err := ValidateRotateFlags(*logRotate, *logMaxSizeMB, *logMaxBackups, *logMaxAgeDays); err != nil {
		_, _ = fmt.Fprintf(stderr, "init logger: %v\n", err)
		return 2
	}

	loggingCfg := LoggerConfigFromRuntimeAndFlags(runtimeCfg, LoggingFlagSet{
		Level:      *logLevel,
		Format:     *logFormat,
		Output:     *logOutput,
		File:       *logFile,
		Rotate:     *logRotate,
		MaxMB:      *logMaxSizeMB,
		MaxBackups: *logMaxBackups,
		MaxAge:     *logMaxAgeDays,
		Compress:   *logCompress,
	}, fs)

	slogLogger, closeLogger, err := logger.NewLoggerWithCloser(loggingCfg, "server")
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "init logger: %v\n", err)
		return 2
	}
	defer func() {
		if err := closeLogger(); err != nil {
			_, _ = fmt.Fprintf(stderr, "close logger: %v\n", err)
		}
	}()

	metadataTimeout, err := ParseMetadataConnectTimeout(runtimeCfg)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "init metadata: %v\n", err)
		return 2
	}

	registry, err := runtimeconfig.ValidateAndBuildRegistry(runtimeCfg)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "validate runtime config: %v\n", err)
		return 2
	}

	server, err := NewServer(*listen, *configPath, resolvedVersion, WithRegistry(registry), WithSlogLogger(slogLogger), WithMiddlewareConfig(MiddlewareConfig{
		MetricsEnabled: metricsEnabled,
		RateLimit: RateLimitConfig{
			Enabled:    *rateLimitEnabled,
			RPS:        *rateLimitRPS,
			Burst:      *rateLimitBurst,
			KeyBy:      *rateLimitKey,
			AllowPaths: ParseCSV(*rateLimitAllowPaths),
		},
		TrustedProxies: proxies,
	}), WithMetadataConfig(MetadataConfig{
		ConnectTimeout: metadataTimeout,
	}))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "build server: %v\n", err)
		return 2
	}

	// Start serving in a background goroutine so we can listen for signals.
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.ListenAndServe()
	}()

	// Wait for SIGINT or SIGTERM, then perform graceful shutdown.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(quit)

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			_, _ = fmt.Fprintf(stderr, "serve http: %v\n", err)
			return 3
		}
	case sig := <-quit:
		_, _ = fmt.Fprintf(stderr, "received signal %s, shutting down\n", sig)
		signal.Stop(quit)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		if err := server.Shutdown(ctx); err != nil {
			cancel()
			_, _ = fmt.Fprintf(stderr, "graceful shutdown: %v\n", err)
			return 3
		}
		cancel()
	}

	return 0
}

func resolveRunVersion(version string) string {
	if version != "" {
		return version
	}
	return publicapi.ReportedVersion()
}

// LoggerConfigFromFlags constructs a logger.Config directly from flag values.
func LoggerConfigFromFlags(level, format, output, file string, rotate bool, maxMB, maxBackups, maxAge int, compress bool) logger.Config {
	cfg := logger.Config{
		Level:    level,
		Format:   format,
		Output:   output,
		FilePath: file,
	}
	if rotate {
		cfg.Rotate = &logger.RotateConfig{
			Enabled:    true,
			MaxSizeMB:  maxMB,
			MaxBackups: maxBackups,
			MaxAgeDays: maxAge,
			Compress:   &compress,
		}
	}
	return cfg
}

// LoggerConfigFromRuntimeAndFlags merges runtime YAML logging settings with CLI flag overrides.
func LoggerConfigFromRuntimeAndFlags(runtime runtimeconfig.Config, flags LoggingFlagSet, fs *flag.FlagSet) logger.Config {
	cfg := logger.Config{
		Level:    resolveRunStringOverride(runtime.Logging.Level, flags.Level, "info", fs, "log-level"),
		Format:   resolveRunStringOverride(runtime.Logging.Format, flags.Format, "json", fs, "log-format"),
		Output:   resolveRunStringOverride(runtime.Logging.Output, flags.Output, "stderr", fs, "log-output"),
		FilePath: resolveRunStringOverride(runtime.Logging.File, flags.File, "", fs, "log-file"),
	}

	if rotateEnabled := resolveRunRotateEnabled(runtime, flags, fs); rotateEnabled {
		cfg.Rotate = &logger.RotateConfig{
			Enabled:    true,
			MaxSizeMB:  resolveRunIntOverride(runtime.Logging.Rotate.MaxSizeMB, flags.MaxMB, 100, fs, "log-max-size-mb"),
			MaxBackups: resolveRunIntOverride(runtime.Logging.Rotate.MaxBackups, flags.MaxBackups, 3, fs, "log-max-backups"),
			MaxAgeDays: resolveRunIntOverride(runtime.Logging.Rotate.MaxAgeDays, flags.MaxAge, 30, fs, "log-max-age-days"),
			Compress:   resolveRunBoolPtrOverride(runtime.Logging.Rotate.Compress, flags.Compress, true, fs, "log-compress"),
		}
	}

	return cfg
}

func resolveRunStringOverride(runtimeVal, flagVal, defaultVal string, fs *flag.FlagSet, flagName string) string {
	if isExplicitRunFlag(fs, flagName) {
		return flagVal
	}
	if runtimeVal != "" {
		return runtimeVal
	}
	if flagVal != defaultVal {
		return flagVal
	}
	return defaultVal
}

func resolveRunIntOverride(runtimeVal *int, flagVal, defaultVal int, fs *flag.FlagSet, flagName string) int {
	if isExplicitRunFlag(fs, flagName) {
		return flagVal
	}
	if runtimeVal != nil {
		return *runtimeVal
	}
	return defaultVal
}

func resolveRunBoolPtrOverride(runtimeVal *bool, flagVal bool, defaultVal bool, fs *flag.FlagSet, flagName string) *bool {
	if isExplicitRunFlag(fs, flagName) {
		return &flagVal
	}
	if runtimeVal != nil {
		return runtimeVal
	}
	return &defaultVal
}

func resolveRunRotateEnabled(runtime runtimeconfig.Config, flags LoggingFlagSet, fs *flag.FlagSet) bool {
	if isExplicitRunFlag(fs, "log-rotate") {
		return flags.Rotate
	}
	if runtime.Logging.Rotate.Enabled != nil {
		return *runtime.Logging.Rotate.Enabled
	}
	return false
}

func isExplicitRunFlag(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

// ParseCSV splits a comma-separated string into trimmed, non-empty items.
func ParseCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

// ValidateRotateFlags checks log rotation parameters when rotation is enabled.
func ValidateRotateFlags(rotate bool, maxMB, maxBackups, maxAge int) error {
	if !rotate {
		return nil
	}
	if maxMB <= 0 {
		return fmt.Errorf("log-max-size-mb must be > 0 when rotation is enabled, got %d", maxMB)
	}
	if maxBackups < 0 {
		return fmt.Errorf("log-max-backups must be >= 0 when rotation is enabled, got %d", maxBackups)
	}
	if maxAge < 0 {
		return fmt.Errorf("log-max-age-days must be >= 0 when rotation is enabled, got %d", maxAge)
	}
	return nil
}

// ParseMetadataConnectTimeout parses and validates metadata.connect_timeout from runtime config.
func ParseMetadataConnectTimeout(runtime runtimeconfig.Config) (time.Duration, error) {
	d, set, err := runtimeconfig.ParseConnectTimeout(runtime.Metadata.ConnectTimeout)
	if err != nil {
		return 0, fmt.Errorf("metadata.connect_timeout: %w", err)
	}
	if !set {
		return 0, nil
	}
	if d <= 0 {
		return 0, fmt.Errorf("metadata.connect_timeout %q: must be positive", runtime.Metadata.ConnectTimeout)
	}
	return d, nil
}
