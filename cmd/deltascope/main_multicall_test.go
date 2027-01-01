// Package main verifies multi-call argv0 and subcommand dispatch for deltascope.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Fanduzi/DeltaScope/internal/interfaces/cli"
	publicapi "github.com/Fanduzi/DeltaScope/pkg/deltascope"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDispatchVersionContract(t *testing.T) {
	previous := cli.Version
	cli.Version = "v1.3.0-test"
	t.Cleanup(func() { cli.Version = previous })

	cliVersionPattern := regexp.MustCompile(`^deltascope v1\.3\.0-test \([^)]+\)$`)

	tests := []struct {
		name        string
		argv0       string
		args        []string
		wantExact   string
		wantPattern *regexp.Regexp
	}{
		{
			name:        "cli default argv0",
			argv0:       "deltascope",
			args:        []string{"--version"},
			wantPattern: cliVersionPattern,
		},
		{
			name:        "custom symlink alias falls back to cli",
			argv0:       "/usr/local/bin/ds",
			args:        []string{"--version"},
			wantPattern: cliVersionPattern,
		},
		{
			name:      "server symlink argv0",
			argv0:     "/usr/local/bin/deltascope-server",
			args:      []string{"--version"},
			wantExact: "v1.3.0-test",
		},
		{
			name:      "server exe argv0",
			argv0:     "deltascope-server.exe",
			args:      []string{"-version"},
			wantExact: "v1.3.0-test",
		},
		{
			name:      "explicit server subcommand",
			argv0:     "deltascope",
			args:      []string{"server", "--version"},
			wantExact: "v1.3.0-test",
		},
		{
			name:      "mcp symlink argv0 single dash",
			argv0:     "/usr/local/bin/deltascope-mcp",
			args:      []string{"-version"},
			wantExact: "v1.3.0-test",
		},
		{
			name:      "mcp symlink argv0 double dash",
			argv0:     "deltascope-mcp",
			args:      []string{"--version"},
			wantExact: "v1.3.0-test",
		},
		{
			name:      "mcp exe argv0 positional version",
			argv0:     "deltascope-mcp.exe",
			args:      []string{"version"},
			wantExact: "v1.3.0-test",
		},
		{
			name:      "explicit mcp subcommand single dash",
			argv0:     "deltascope",
			args:      []string{"mcp", "-version"},
			wantExact: "v1.3.0-test",
		},
		{
			name:      "explicit mcp subcommand double dash",
			argv0:     "deltascope",
			args:      []string{"mcp", "--version"},
			wantExact: "v1.3.0-test",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := dispatch(tc.argv0, tc.args, strings.NewReader(""), &stdout, &stderr)
			if code != 0 {
				t.Fatalf("dispatch(%q, %v) exit = %d, want 0 (stderr=%q)", tc.argv0, tc.args, code, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("expected empty stderr, got %q", stderr.String())
			}
			got := strings.TrimSpace(stdout.String())
			if tc.wantExact != "" && got != tc.wantExact {
				t.Fatalf("stdout = %q, want %q", got, tc.wantExact)
			}
			if tc.wantPattern != nil && !tc.wantPattern.MatchString(got) {
				t.Fatalf("stdout = %q, want match %s", got, tc.wantPattern)
			}
		})
	}
}

func TestDispatchUnsetVersionUsesReportedVersion(t *testing.T) {
	previous := cli.Version
	cli.Version = ""
	t.Cleanup(func() { cli.Version = previous })

	want := publicapi.ReportedVersion()
	if want == "" {
		t.Fatal("expected non-empty ReportedVersion")
	}

	for _, tc := range []struct {
		name  string
		argv0 string
		args  []string
		exact bool
	}{
		{name: "cli", argv0: "deltascope", args: []string{"--version"}, exact: false},
		{name: "server symlink", argv0: "deltascope-server", args: []string{"--version"}, exact: true},
		{name: "server subcommand", argv0: "deltascope", args: []string{"server", "--version"}, exact: true},
		{name: "mcp symlink", argv0: "deltascope-mcp", args: []string{"-version"}, exact: true},
		{name: "mcp subcommand", argv0: "deltascope", args: []string{"mcp", "-version"}, exact: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := dispatch(tc.argv0, tc.args, strings.NewReader(""), &stdout, &stderr)
			if code != 0 {
				t.Fatalf("exit = %d, want 0 (stderr=%q)", code, stderr.String())
			}
			got := strings.TrimSpace(stdout.String())
			if tc.exact {
				if got != want {
					t.Fatalf("stdout = %q, want %q", got, want)
				}
			} else if !strings.HasPrefix(got, "deltascope "+want+" (") {
				t.Fatalf("stdout = %q, want prefix %q", got, "deltascope "+want+" (")
			}
		})
	}
}

func TestDispatchPassthroughFlagsAndExistingCLI(t *testing.T) {
	t.Run("mcp subcommand forwards native flags", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := dispatch("deltascope", []string{"mcp", "--log-output", "stdout"}, strings.NewReader(""), &stdout, &stderr)
		if code != 2 {
			t.Fatalf("exit = %d, want 2 (stderr=%q)", code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "stdout is forbidden") {
			t.Fatalf("expected stdout-forbidden error, got %q", stderr.String())
		}
	})

	t.Run("server subcommand forwards native flags", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := dispatch("deltascope", []string{"server", "--log-rotate", "--log-max-size-mb", "0"}, strings.NewReader(""), &stdout, &stderr)
		if code != 2 {
			t.Fatalf("exit = %d, want 2 (stderr=%q)", code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "log-max-size-mb must be > 0") {
			t.Fatalf("expected rotate validation error, got %q", stderr.String())
		}
	})

	t.Run("server help exits zero and prints server flags", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := dispatch("deltascope", []string{"server", "--help"}, strings.NewReader(""), &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (stderr=%q)", code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "-listen") || !strings.Contains(stderr.String(), "-runtime-config") {
			t.Fatalf("expected server flag usage, got %q", stderr.String())
		}
	})

	t.Run("mcp help prints mcp flags", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := dispatch("deltascope", []string{"mcp", "-help"}, strings.NewReader(""), &stdout, &stderr)
		if code != 2 {
			t.Fatalf("exit = %d, want 2 (stderr=%q)", code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "-connections-path") {
			t.Fatalf("expected mcp flag usage, got %q", stderr.String())
		}
	})

	t.Run("custom alias executes normal cli audit subcommand", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := dispatch("ds", []string{"audit", "--dialect", "mysql", "--sql", "SELECT 1;", "--format", "json"}, strings.NewReader(""), &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (stderr=%q)", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), `"verdict"`) {
			t.Fatalf("expected audit JSON output, got %q", stdout.String())
		}
	})
}

func TestMultiCallBinarySymlinkAndSubcommandExecution(t *testing.T) {
	dir := t.TempDir()
	binPath := filepath.Join(dir, "deltascope")
	const testVersion = "v9.8.7"

	buildCmd := exec.Command(
		"go", "build",
		"-ldflags", "-X github.com/Fanduzi/DeltaScope/internal/interfaces/cli.Version="+testVersion,
		"-o", binPath,
		".",
	)
	if output, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build multi-call deltascope binary: %v\n%s", err, string(output))
	}

	mcpLink := filepath.Join(dir, "deltascope-mcp")
	serverLink := filepath.Join(dir, "deltascope-server")
	aliasLink := filepath.Join(dir, "ds")
	for _, link := range []string{mcpLink, serverLink, aliasLink} {
		if err := os.Symlink("deltascope", link); err != nil {
			t.Fatalf("create symlink %s: %v", link, err)
		}
	}

	cliPattern := regexp.MustCompile(`^deltascope v9\.8\.7 \([^)]+\)$`)

	for _, tc := range []struct {
		name        string
		exe         string
		args        []string
		wantExact   string
		wantPattern *regexp.Regexp
	}{
		{name: "deltascope --version", exe: binPath, args: []string{"--version"}, wantPattern: cliPattern},
		{name: "ds --version", exe: aliasLink, args: []string{"--version"}, wantPattern: cliPattern},
		{name: "deltascope-server --version", exe: serverLink, args: []string{"--version"}, wantExact: testVersion},
		{name: "deltascope server --version", exe: binPath, args: []string{"server", "--version"}, wantExact: testVersion},
		{name: "deltascope-mcp -version", exe: mcpLink, args: []string{"-version"}, wantExact: testVersion},
		{name: "deltascope-mcp --version", exe: mcpLink, args: []string{"--version"}, wantExact: testVersion},
		{name: "deltascope mcp -version", exe: binPath, args: []string{"mcp", "-version"}, wantExact: testVersion},
		{name: "deltascope mcp --version", exe: binPath, args: []string{"mcp", "--version"}, wantExact: testVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(tc.exe, tc.args...)
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("exec %s %v failed: %v (stderr=%q)", tc.exe, tc.args, err, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("expected empty stderr, got %q", stderr.String())
			}
			got := strings.TrimSpace(stdout.String())
			if tc.wantExact != "" && got != tc.wantExact {
				t.Fatalf("stdout = %q, want %q", got, tc.wantExact)
			}
			if tc.wantPattern != nil && !tc.wantPattern.MatchString(got) {
				t.Fatalf("stdout = %q, want pattern %s", got, tc.wantPattern)
			}
		})
	}

	t.Run("mcp stdio via symlink and subcommand", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			exe  string
			args []string
		}{
			{name: "symlink", exe: mcpLink},
			{name: "subcommand", exe: binPath, args: []string{"mcp"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()

				client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "multicall-test", Version: "v0.0.1"}, nil)
				session, err := client.Connect(ctx, &sdkmcp.CommandTransport{
					Command: exec.Command(tc.exe, tc.args...),
				}, nil)
				if err != nil {
					t.Fatalf("connect mcp server (%s): %v", tc.name, err)
				}
				t.Cleanup(func() { _ = session.Close() })

				info := session.InitializeResult().ServerInfo
				if info == nil || info.Name != "deltascope-mcp" || info.Version != testVersion {
					t.Fatalf("unexpected server info: %#v", info)
				}

				res, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
					Name:      "audit_sql",
					Arguments: map[string]any{"sql": "delete from users"},
				})
				if err != nil {
					t.Fatalf("call audit_sql: %v", err)
				}
				body, ok := res.StructuredContent.(map[string]any)
				if !ok || body["verdict"] != "reject" {
					t.Fatalf("unexpected audit_sql result: %#v", res.StructuredContent)
				}
			})
		}
	})

	t.Run("http server via symlink serves version and shuts down on SIGTERM", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("reserve port: %v", err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		cmd := exec.Command(serverLink, "--listen", addr)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatalf("start deltascope-server symlink: %v", err)
		}
		defer func() {
			if cmd.Process != nil && cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
			}
		}()

		client := &http.Client{Timeout: time.Second}
		deadline := time.Now().Add(10 * time.Second)
		var versionResp struct {
			Version string `json:"version"`
		}
		ready := false
		for time.Now().Before(deadline) {
			resp, reqErr := client.Get("http://" + addr + "/version")
			if reqErr == nil {
				decErr := json.NewDecoder(resp.Body).Decode(&versionResp)
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK && decErr == nil {
					ready = true
					break
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !ready {
			t.Fatalf("deltascope-server symlink did not become ready on %s (stderr=%q)", addr, stderr.String())
		}
		if versionResp.Version != testVersion {
			t.Fatalf("GET /version = %q, want %q", versionResp.Version, testVersion)
		}

		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("send SIGTERM: %v", err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatalf("wait for graceful shutdown: %v (stderr=%q)", err, stderr.String())
		}
	})
}
