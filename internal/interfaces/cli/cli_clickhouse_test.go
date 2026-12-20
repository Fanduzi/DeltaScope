// Package cli verifies ClickHouse CLI audit, rules, and query-access surfaces.
package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestCLIAuditClickHouseOfflineJSON(t *testing.T) {
	previous := newMetadataClient
	metadataCalls := 0
	newMetadataClient = func(options auditConnectionOptions) (metadataClient, error) {
		metadataCalls++
		t.Fatalf("offline ClickHouse audit must never open a database connection, got options=%+v", options)
		return nil, nil
	}
	t.Cleanup(func() { newMetadataClient = previous })

	stdout := &strings.Builder{}
	stderr := &strings.Builder{}
	code := Execute(
		context.Background(),
		[]string{
			"audit",
			"--dialect", "clickhouse",
			"--format", "json",
			"--fail-on", "none",
			"--sql", "CREATE TABLE analytics.events (id Nullable(UInt64)) ENGINE = MergeTree() ORDER BY id;",
		},
		strings.NewReader(""),
		stdout,
		stderr,
	)
	if code != 0 {
		t.Fatalf("expected exit 0 with --fail-on none, got %d stderr=%q", code, stderr.String())
	}
	if metadataCalls != 0 {
		t.Fatalf("expected 0 metadata client calls in offline mode, got %d", metadataCalls)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(stdout.String()), &payload); err != nil {
		t.Fatalf("unmarshal json: %v\nstdout=%s", err, stdout.String())
	}
	ctxMap, ok := payload["context"].(map[string]any)
	if !ok || ctxMap["mode"] != "offline" || ctxMap["dialect"] != "clickhouse" {
		t.Fatalf("expected offline clickhouse context, got %#v", payload["context"])
	}
	if payload["verdict"] != "reject" {
		t.Fatalf("expected reject verdict for nullable ORDER BY key, got %#v", payload["verdict"])
	}
	if !strings.Contains(stdout.String(), "ddl.ch.table.order_by.nullable.forbid") {
		t.Fatalf("expected ddl.ch.table.order_by.nullable.forbid finding, got %s", stdout.String())
	}
}

func TestCLIRulesListClickHouse(t *testing.T) {
	stdout := &strings.Builder{}
	stderr := &strings.Builder{}
	code := Execute(
		context.Background(),
		[]string{"rules", "list", "--dialect", "clickhouse", "--format", "json"},
		strings.NewReader(""),
		stdout,
		stderr,
	)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "ddl.ch.table.order_by.require") || !strings.Contains(stdout.String(), "dml.ch.select.final.warn") {
		t.Fatalf("expected ClickHouse rules in rules list output, got %s", stdout.String())
	}
}

func TestCLIQueryAccessAnalyzeClickHouseOffline(t *testing.T) {
	stdout := &strings.Builder{}
	stderr := &strings.Builder{}
	code := Execute(
		context.Background(),
		[]string{
			"query-access", "analyze",
			"--dialect", "clickhouse",
			"--sql", "SELECT event_id, tenant FROM analytics.events PREWHERE tenant = 'acme'",
		},
		strings.NewReader(""),
		stdout,
		stderr,
	)
	if code != 0 {
		t.Fatalf("expected exit 0 (admissible), got %d stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	if !strings.Contains(stdout.String(), `"admission": "admissible"`) && !strings.Contains(stdout.String(), `"admission":"admissible"`) {
		t.Fatalf("expected admissible result, got %s", stdout.String())
	}
}

func TestCLIAuditClickHouseMetadataUsesDefaultPort9000(t *testing.T) {
	previous := newMetadataClient
	client := &fakeMetadataClient{
		version:        "ClickHouse 26.8.1.42",
		detectDialect:  spec.DialectClickHouse,
		schemasByTable: map[string][]string{"events": {"analytics"}},
		snapshot: &spec.TableSnapshot{
			Schema: "analytics",
			Exists: true,
			ClickHouse: &spec.ClickHouseTableSnapshot{
				Engine:       "MergeTree",
				ColumnsKnown: true,
				Columns:      map[string]spec.ClickHouseColumn{"event_id": {Name: "event_id", RawType: "UInt64"}},
			},
		},
	}
	newMetadataClient = func(options auditConnectionOptions) (metadataClient, error) {
		client.options = options
		return client, nil
	}
	t.Cleanup(func() { newMetadataClient = previous })

	stdout := &strings.Builder{}
	stderr := &strings.Builder{}
	code := Execute(
		context.Background(),
		[]string{
			"audit",
			"--dialect", "clickhouse",
			"--host", "127.0.0.1",
			"--user", "deltascope",
			"--database", "analytics",
			"--format", "json",
			"--fail-on", "none",
			"--sql", "ALTER TABLE events ADD COLUMN payload String;",
		},
		strings.NewReader(""),
		stdout,
		stderr,
	)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d stderr=%q", code, stderr.String())
	}
	if client.options.Port != 9000 {
		t.Fatalf("expected ClickHouse omitted default port 9000, got %d", client.options.Port)
	}
	if client.options.Dialect != string(spec.DialectClickHouse) || client.options.Database != "analytics" {
		t.Fatalf("unexpected client options: %+v", client.options)
	}
}
