// Package main starts the DeltaScope HTTP service.
package main

import (
	"flag"
	"os"
	"time"

	"github.com/Fanduzi/DeltaScope/internal/infrastructure/logger"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/runtimeconfig"
	httpapi "github.com/Fanduzi/DeltaScope/internal/interfaces/http"
	publicapi "github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

// Version is the optional ldflags-injected release version printed by the
// HTTP service entrypoint. Empty means the process reports Go build information.
var Version string

func currentVersion() string {
	if Version != "" {
		return Version
	}
	return publicapi.ReportedVersion()
}

func main() {
	os.Exit(httpapi.Run(os.Args[1:], os.Stdout, os.Stderr, currentVersion()))
}

func loggerConfigFromFlags(level, format, output, file string, rotate bool, maxMB, maxBackups, maxAge int, compress bool) logger.Config {
	return httpapi.LoggerConfigFromFlags(level, format, output, file, rotate, maxMB, maxBackups, maxAge, compress)
}

type loggingFlagSet struct {
	level      string
	format     string
	output     string
	file       string
	rotate     bool
	maxMB      int
	maxBackups int
	maxAge     int
	compress   bool
}

func loggerConfigFromRuntimeAndFlags(runtime runtimeconfig.Config, flags loggingFlagSet, fs *flag.FlagSet) logger.Config {
	return httpapi.LoggerConfigFromRuntimeAndFlags(runtime, httpapi.LoggingFlagSet{
		Level:      flags.level,
		Format:     flags.format,
		Output:     flags.output,
		File:       flags.file,
		Rotate:     flags.rotate,
		MaxMB:      flags.maxMB,
		MaxBackups: flags.maxBackups,
		MaxAge:     flags.maxAge,
		Compress:   flags.compress,
	}, fs)
}

func parseCSV(raw string) []string {
	return httpapi.ParseCSV(raw)
}

func validateRotateFlags(rotate bool, maxMB, maxBackups, maxAge int) error {
	return httpapi.ValidateRotateFlags(rotate, maxMB, maxBackups, maxAge)
}

func parseMetadataConnectTimeout(runtime runtimeconfig.Config) (time.Duration, error) {
	return httpapi.ParseMetadataConnectTimeout(runtime)
}
