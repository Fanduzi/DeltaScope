// Package mcpapi exposes the MCP adapter for DeltaScope.
package mcpapi

import (
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/application/connresolve"
	ifaceconn "github.com/Fanduzi/DeltaScope/internal/interfaces/metadata"
	"go.yaml.in/yaml/v3"
)

const maxTLSCAFileBytes int64 = 1 << 20 // 1 MiB cap to guard against DoS reads.

var errConnectionTLSNoSocket = errors.New("connection tls_mode=enabled cannot be used with socket")

// MetadataSource identifies how one metadata-aware audit connection was selected.
type MetadataSource string

const (
	// MetadataSourceNone indicates the request stayed offline.
	MetadataSourceNone MetadataSource = "none"
	// MetadataSourceConnectionRef indicates the request used a named connection reference.
	MetadataSourceConnectionRef MetadataSource = "connection_ref"
	// MetadataSourceDirect indicates the request used direct inline connection settings.
	MetadataSourceDirect MetadataSource = "direct"
)

// DefaultConnectionsPath is the default local path used to resolve MCP connection_ref names.
const DefaultConnectionsPath = "~/.config/deltascope/connections.yaml"

// AuditSQLParams describes the MCP-facing audit_sql request contract.
type AuditSQLParams struct {
	SQL             string           `json:"sql"`
	Dialect         string           `json:"dialect,omitempty"`
	ConfigPath      string           `json:"config_path,omitempty"`
	Preset          string           `json:"preset,omitempty"`
	TargetVersion   string           `json:"target_version,omitempty"`
	MigrationFormat string           `json:"migration_format,omitempty"`
	ConnectionRef   string           `json:"connection_ref,omitempty"`
	Connection      *ConnectionInput `json:"connection,omitempty"`
}

type ConnectionInput = ifaceconn.ConnectionInput

// ResolvedConnection is the normalized metadata-aware connection used by MCP audit flows.
type ResolvedConnection struct {
	Enabled        bool
	Source         MetadataSource
	RefName        string
	RefPath        string
	Host           string
	Port           int
	Socket         string
	User           string
	Database       string
	Schema         string
	Dialect        string
	Password       string
	ConnectTimeout string
	TLSMode        string
	CACert         *x509.CertPool
}

// ResolveConnectionOptions configures connection resolution dependencies.
type ResolveConnectionOptions struct {
	ConnectionsPath string
	LookupEnv       func(string) (string, bool)
	ReadFile        func(string) ([]byte, error)
}

type connectionConfigFile struct {
	Connections map[string]ConnectionInput `yaml:"connections"`
}

// ResolveAuditConnection validates and normalizes the MCP audit_sql connection inputs.
func ResolveAuditConnection(params AuditSQLParams, options ResolveConnectionOptions) (ResolvedConnection, error) {
	if strings.TrimSpace(params.ConnectionRef) != "" && params.Connection != nil {
		return ResolvedConnection{}, errors.New("connection_ref and connection are mutually exclusive")
	}
	if strings.TrimSpace(params.ConnectionRef) == "" && params.Connection == nil {
		return ResolvedConnection{Source: MetadataSourceNone}, nil
	}

	switch {
	case strings.TrimSpace(params.ConnectionRef) != "":
		refName := strings.TrimSpace(params.ConnectionRef)
		configPath := strings.TrimSpace(options.ConnectionsPath)
		if configPath == "" {
			configPath = DefaultConnectionsPath
		}
		input, err := loadConnectionConfig(refName, options)
		if err != nil {
			return ResolvedConnection{}, err
		}
		return buildResolvedConnection(input, MetadataSourceConnectionRef, refName, configPath, options)
	default:
		return buildResolvedConnection(*params.Connection, MetadataSourceDirect, "", "", options)
	}
}

func buildResolvedConnection(input ConnectionInput, source MetadataSource, refName string, refPath string, options ResolveConnectionOptions) (ResolvedConnection, error) {
	if err := ifaceconn.ValidateConnectionInput(input); err != nil {
		return ResolvedConnection{}, err
	}
	if strings.TrimSpace(input.Socket) != "" && strings.TrimSpace(input.TLSMode) == "enabled" {
		return ResolvedConnection{}, errConnectionTLSNoSocket
	}

	resolvedCfg, err := connresolve.Resolve(connresolve.Request{
		Host:           input.Host,
		Port:           input.Port,
		PortExplicit:   input.Port != 0,
		User:           input.User,
		Socket:         input.Socket,
		Database:       input.Database,
		Schema:         input.Schema,
		Password:       input.Password,
		PasswordEnv:    input.PasswordEnv,
		PasswordFile:   input.PasswordFile,
		ConnectTimeout: input.ConnectTimeout,
		TLSMode:        input.TLSMode,
		TLSCAFile:      input.TLSCAFile,
	}, connresolve.Options{
		LookupEnv: options.LookupEnv,
		ReadFile:  boundedConnectionFileReader(options.ReadFile),
	})
	if err != nil {
		var resolveErr *connresolve.Error
		if errors.As(err, &resolveErr) && resolveErr.Code == connresolve.CodePasswordSource {
			return ResolvedConnection{}, fmt.Errorf("connection %w", resolveErr)
		}
		return ResolvedConnection{}, err
	}

	return ResolvedConnection{
		Enabled:        true,
		Source:         source,
		RefName:        refName,
		RefPath:        refPath,
		Host:           resolvedCfg.Host,
		Port:           resolvedCfg.Port,
		Socket:         resolvedCfg.Socket,
		User:           resolvedCfg.User,
		Database:       resolvedCfg.Database,
		Schema:         resolvedCfg.Schema,
		Dialect:        strings.TrimSpace(input.Dialect),
		Password:       resolvedCfg.Password,
		ConnectTimeout: strings.TrimSpace(input.ConnectTimeout),
		TLSMode:        resolvedCfg.TLSMode,
		CACert:         resolvedCfg.CACert,
	}, nil
}

func boundedConnectionFileReader(customRead func(string) ([]byte, error)) func(string) ([]byte, error) {
	if customRead != nil {
		return func(path string) ([]byte, error) {
			data, err := customRead(path)
			if err != nil {
				return nil, err
			}
			if int64(len(data)) > maxTLSCAFileBytes {
				return nil, errors.New("file exceeds maximum allowed size")
			}
			return data, nil
		}
	}
	return func(path string) ([]byte, error) {
		return readBoundedRegularFile(path, maxTLSCAFileBytes)
	}
}

func readBoundedRegularFile(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("file must be a regular file")
	}
	if info.Size() > maxBytes {
		return nil, errors.New("file exceeds maximum allowed size")
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	openedInfo, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !openedInfo.Mode().IsRegular() {
		return nil, errors.New("file must be a regular file")
	}

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("file exceeds maximum allowed size")
	}
	return data, nil
}

func loadConnectionConfig(name string, options ResolveConnectionOptions) (ConnectionInput, error) {
	path := strings.TrimSpace(options.ConnectionsPath)
	if path == "" {
		path = DefaultConnectionsPath
	}
	data, err := readConnectionFile(path, options)
	if err != nil {
		return ConnectionInput{}, err
	}

	var file connectionConfigFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return ConnectionInput{}, fmt.Errorf("connection_ref config: %w", err)
	}

	connection, ok := file.Connections[strings.TrimSpace(name)]
	if !ok {
		return ConnectionInput{}, fmt.Errorf("unknown connection_ref %q", name)
	}
	return connection, nil
}

func readConnectionFile(path string, options ResolveConnectionOptions) ([]byte, error) {
	readFile := options.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	expanded, err := ifaceconn.ExpandHome(path)
	if err != nil {
		return nil, err
	}
	data, err := readFile(expanded)
	if err != nil {
		return nil, fmt.Errorf("read connections config: %w", err)
	}
	return data, nil
}
