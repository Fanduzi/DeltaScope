// Package mcpapi exposes the MCP adapter for DeltaScope.
package mcpapi

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"time"

	"github.com/Fanduzi/DeltaScope/internal/infrastructure/logger"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/runtimeconfig"
	publicapi "github.com/Fanduzi/DeltaScope/pkg/deltascope"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// LoggingFlagSet holds parsed logging flag values for MCP server startup.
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

// RunOptions configures optional hooks for running the MCP server entrypoint.
type RunOptions struct {
	NewServer func(Config) *sdkmcp.Server
	RunServer func(*sdkmcp.Server) error
}

// Run parses MCP CLI flags and serves the DeltaScope MCP server over stdio.
// It returns the process exit code.
func Run(args []string, stdout, stderr io.Writer, version string) int {
	return RunWithOptions(args, stdout, stderr, version, RunOptions{})
}

// RunWithOptions parses MCP CLI flags and serves the DeltaScope MCP server
// using the supplied lifecycle hooks (defaulting to NewServer and StdioTransport).
func RunWithOptions(args []string, stdout, stderr io.Writer, version string, opts RunOptions) (exitCode int) {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}

	defer func() {
		if r := recover(); r != nil {
			buf := make([]byte, 4096)
			n := runtime.Stack(buf, false)
			_, _ = fmt.Fprintf(stderr, "FATAL: MCP server panic: %v\nStack trace:\n%s", r, string(buf[:n]))
			exitCode = 4
		}
	}()

	if len(args) == 1 {
		for _, arg := range args {
			if arg == "version" || arg == "help" {
				args = []string{"-" + arg}
			}
		}
	}

	flags := flag.NewFlagSet("deltascope-mcp", flag.ContinueOnError)
	flags.SetOutput(stderr)

	showVersion := flags.Bool("version", false, "print the DeltaScope MCP build version")
	connectionsPath := flags.String("connections-path", "", "override the connection_ref config file path")
	logLevel := flags.String("log-level", "info", "log verbosity: debug, info, warn, error")
	logFormat := flags.String("log-format", "json", "log format: json, text")
	logOutput := flags.String("log-output", "stderr", "log destination: stderr, stdout, file")
	logFile := flags.String("log-file", "", "log file path (required when --log-output=file)")
	logRotate := flags.Bool("log-rotate", false, "enable log file rotation (requires --log-output=file)")
	logMaxSizeMB := flags.Int("log-max-size-mb", 100, "max log file size in MB before rotation")
	logMaxBackups := flags.Int("log-max-backups", 3, "max number of rotated log files to retain")
	logMaxAgeDays := flags.Int("log-max-age-days", 30, "max number of days to retain rotated log files")
	logCompress := flags.Bool("log-compress", true, "compress rotated log files")
	runtimeConfigPath := flags.String("runtime-config", "", "path to DeltaScope runtime config YAML")
	if err := flags.Parse(args); err != nil {
		return 2
	}

	resolvedVersion := resolveRunVersion(version)
	if *showVersion {
		_, _ = fmt.Fprintln(stdout, resolvedVersion)
		return 0
	}

	runtimeCfg, err := runtimeconfig.Load(*runtimeConfigPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "load runtime config: %v\n", err)
		return 2
	}

	if err := validateRunRotateFlags(*logRotate, *logMaxSizeMB, *logMaxBackups, *logMaxAgeDays); err != nil {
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
	}, flags)

	slogLogger, closeLogger, slogErr := logger.NewLoggerWithCloser(loggingCfg, "mcp")
	if slogErr != nil {
		_, _ = fmt.Fprintf(stderr, "init logger: %v\n", slogErr)
		return 2
	}
	defer func() {
		if err := closeLogger(); err != nil {
			_, _ = fmt.Fprintf(stderr, "close logger: %v\n", err)
		}
	}()

	metadataTimeout, metadataErr := ParseMetadataConnectTimeout(runtimeCfg)
	if metadataErr != nil {
		_, _ = fmt.Fprintf(stderr, "init metadata: %v\n", metadataErr)
		return 2
	}

	newServer := opts.NewServer
	if newServer == nil {
		newServer = NewServer
	}
	runServer := opts.RunServer
	if runServer == nil {
		runServer = func(server *sdkmcp.Server) error {
			return server.Run(context.Background(), &sdkmcp.StdioTransport{})
		}
	}

	server := newServer(Config{
		Version:                resolvedVersion,
		ConnectionsPath:        *connectionsPath,
		Logger:                 slogLogger,
		MetadataConnectTimeout: metadataTimeout,
	})
	if err := runServer(server); err != nil {
		_, _ = fmt.Fprintf(stderr, "serve mcp: %v\n", err)
		return 3
	}
	return 0
}

func resolveRunVersion(version string) string {
	if version != "" {
		return version
	}
	return publicapi.ReportedVersion()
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

func resolveRunRotateEnabled(runtime runtimeconfig.Config, flags LoggingFlagSet, fs *flag.FlagSet) bool {
	if isExplicitRunFlag(fs, "log-rotate") {
		return flags.Rotate
	}
	if runtime.Logging.Rotate.Enabled != nil {
		return *runtime.Logging.Rotate.Enabled
	}
	return false
}

func resolveRunStringOverride(runtimeVal, flagVal, defaultVal string, fs *flag.FlagSet, flagName string) string {
	if isExplicitRunFlag(fs, flagName) {
		return flagVal
	}
	if runtimeVal != "" {
		return runtimeVal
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

func isExplicitRunFlag(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

func validateRunRotateFlags(rotate bool, maxMB, maxBackups, maxAge int) error {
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
