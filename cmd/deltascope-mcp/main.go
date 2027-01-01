// Package main starts the DeltaScope MCP server.
package main

import (
	"context"
	"flag"
	"io"
	"os"
	"time"

	"github.com/Fanduzi/DeltaScope/internal/infrastructure/logger"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/runtimeconfig"
	mcpapi "github.com/Fanduzi/DeltaScope/internal/interfaces/mcp"
	publicapi "github.com/Fanduzi/DeltaScope/pkg/deltascope"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Version is the optional ldflags-injected release version printed by the
// MCP service entrypoint. Empty means the process reports Go build information.
var Version string

func currentVersion() string {
	if Version != "" {
		return Version
	}
	return publicapi.ReportedVersion()
}

var newMCPServer = mcpapi.NewServer
var runMCPServer = func(server *sdkmcp.Server) error {
	return server.Run(context.Background(), &sdkmcp.StdioTransport{})
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout io.Writer, stderr io.Writer) int {
	return mcpapi.RunWithOptions(args, stdout, stderr, currentVersion(), mcpapi.RunOptions{
		NewServer: newMCPServer,
		RunServer: runMCPServer,
	})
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

func mcpLoggerConfigFromRuntimeAndFlags(runtime runtimeconfig.Config, flags loggingFlagSet, fs *flag.FlagSet) logger.Config {
	return mcpapi.LoggerConfigFromRuntimeAndFlags(runtime, mcpapi.LoggingFlagSet{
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

func parseMCPMetadataConnectTimeout(runtime runtimeconfig.Config) (time.Duration, error) {
	return mcpapi.ParseMetadataConnectTimeout(runtime)
}
