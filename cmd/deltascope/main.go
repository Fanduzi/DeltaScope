// Package main starts the deltascope multi-call executable.
package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/interfaces/cli"
	httpapi "github.com/Fanduzi/DeltaScope/internal/interfaces/http"
	mcpapi "github.com/Fanduzi/DeltaScope/internal/interfaces/mcp"
	publicapi "github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

func main() {
	os.Exit(dispatch(os.Args[0], os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func resolvedVersion() string {
	if cli.Version != "" {
		return cli.Version
	}
	return publicapi.ReportedVersion()
}

func invokeName(argv0 string) string {
	base := filepath.Base(argv0)
	if strings.HasSuffix(strings.ToLower(base), ".exe") {
		base = base[:len(base)-4]
	}
	return base
}

func dispatch(argv0 string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	switch invokeName(argv0) {
	case "deltascope-mcp":
		return mcpapi.Run(args, stdout, stderr, resolvedVersion())
	case "deltascope-server":
		return httpapi.Run(args, stdout, stderr, resolvedVersion())
	}

	if len(args) > 0 {
		switch args[0] {
		case "mcp":
			return mcpapi.Run(args[1:], stdout, stderr, resolvedVersion())
		case "server":
			return httpapi.Run(args[1:], stdout, stderr, resolvedVersion())
		}
	}

	return cli.Execute(context.Background(), args, stdin, stdout, stderr)
}
