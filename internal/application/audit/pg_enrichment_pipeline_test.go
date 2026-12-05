package audit

import (
	"context"
	"errors"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestPGEnrichmentPipelineMetadataInvariants(t *testing.T) {
	t.Parallel()

	const (
		wantTotal       = 53
		wantFreshPrefix = 45
		wantFullBatch   = 8
	)

	if len(pgEnrichmentPasses) != wantTotal {
		t.Fatalf("len(pgEnrichmentPasses) = %d, want %d", len(pgEnrichmentPasses), wantTotal)
	}

	seenNames := make(map[string]int, len(pgEnrichmentPasses))
	var freshCount, fullCount int
	for i, pass := range pgEnrichmentPasses {
		if pass.name == "" {
			t.Fatalf("pass[%d] has empty name", i)
		}
		if prev, dup := seenNames[pass.name]; dup {
			t.Fatalf("duplicate pass name %q at indexes %d and %d", pass.name, prev, i)
		}
		seenNames[pass.name] = i
		if pass.run == nil {
			t.Fatalf("pass[%d] (%s) has nil run function", i, pass.name)
		}
		switch pass.scope {
		case pgScopeFreshPrefix:
			freshCount++
		case pgScopeFullBatch:
			fullCount++
		default:
			t.Fatalf("pass[%d] (%s) has invalid scope %d", i, pass.name, pass.scope)
		}
	}

	if freshCount != wantFreshPrefix || fullCount != wantFullBatch {
		t.Fatalf("scope counts = (%d freshPrefix, %d fullBatch), want (%d, %d)",
			freshCount, fullCount, wantFreshPrefix, wantFullBatch)
	}
}

func TestPGEnrichmentPipelineExactOrderAndScopes(t *testing.T) {
	t.Parallel()

	want := []struct {
		name  string
		scope pgPassScope
	}{
		{"check_qualified_references", pgScopeFreshPrefix},
		{"check_integers", pgScopeFreshPrefix},
		{"partition_constraints", pgScopeFreshPrefix},
		{"operator_changes", pgScopeFreshPrefix},
		{"type_changes", pgScopeFreshPrefix},
		{"composite_types", pgScopeFreshPrefix},
		{"enums", pgScopeFreshPrefix},
		{"create_schemas", pgScopeFreshPrefix},
		{"collation_change", pgScopeFreshPrefix},
		{"foreign_table_changes", pgScopeFreshPrefix},
		{"wrapper_changes", pgScopeFreshPrefix},
		{"sequence_changes", pgScopeFreshPrefix},
		{"policy_changes", pgScopeFreshPrefix},
		{"text_search_changes", pgScopeFreshPrefix},
		{"collation_refresh", pgScopeFreshPrefix},
		{"operator_families", pgScopeFreshPrefix},
		{"index_includes", pgScopeFreshPrefix},
		{"index_opclasses", pgScopeFreshPrefix},
		{"publication_changes", pgScopeFreshPrefix},
		{"subscription_changes", pgScopeFreshPrefix},
		{"language_declarations", pgScopeFreshPrefix},
		{"grant_declarations", pgScopeFreshPrefix},
		{"index_destinations", pgScopeFreshPrefix},
		{"index_options", pgScopeFreshPrefix},
		{"index_attachments", pgScopeFreshPrefix},
		{"create_storage", pgScopeFreshPrefix},
		{"create_typed", pgScopeFreshPrefix},
		{"create_destinations", pgScopeFreshPrefix},
		{"create_column_types", pgScopeFreshPrefix},
		{"create_foreign_keys", pgScopeFreshPrefix},
		{"create_sources", pgScopeFreshPrefix},
		{"create_default_partitions", pgScopeFreshPrefix},
		{"create_view_targets", pgScopeFreshPrefix},
		{"view_defaults", pgScopeFreshPrefix},
		{"materialized_view_extensions", pgScopeFreshPrefix},
		{"view_owners", pgScopeFreshPrefix},
		{"view_namespaces", pgScopeFreshPrefix},
		{"drop_views", pgScopeFreshPrefix},
		{"destructive_table_relations", pgScopeFreshPrefix},
		{"refresh_materialized_views", pgScopeFreshPrefix},
		{"bulk_tablespaces", pgScopeFreshPrefix},
		{"column_traversal", pgScopeFreshPrefix},
		{"drop_constraint_references", pgScopeFreshPrefix},
		{"foreign_key_references", pgScopeFreshPrefix},
		{"constraint_using_indexes", pgScopeFullBatch},
		{"replica_identity_indexes", pgScopeFullBatch},
		{"table_tablespaces", pgScopeFullBatch},
		{"table_access_methods", pgScopeFullBatch},
		{"table_persistence", pgScopeFullBatch},
		{"table_namespaces", pgScopeFullBatch},
		{"table_owners", pgScopeFullBatch},
		{"column_types", pgScopeFullBatch},
		{"drop_column_dependencies", pgScopeFreshPrefix},
	}

	if len(pgEnrichmentPasses) != len(want) {
		t.Fatalf("len(pgEnrichmentPasses) = %d, want %d", len(pgEnrichmentPasses), len(want))
	}
	for i, w := range want {
		got := pgEnrichmentPasses[i]
		if got.name != w.name || got.scope != w.scope {
			t.Fatalf("pass[%d] = (%q, scope=%d), want (%q, scope=%d)", i, got.name, got.scope, w.name, w.scope)
		}
	}
}

func TestPGEnrichmentPassAdaptersForwardExactSliceAndSnapshots(t *testing.T) {
	t.Parallel()

	req := &MetadataRequest{Schema: "public"}
	stmts := []spec.Statement{
		{RawSQL: "SELECT 1"},
		{RawSQL: "SELECT 2"},
		{RawSQL: "SELECT 3"},
	}
	snap := &spec.TableSnapshot{Table: &spec.Table{Name: "users"}}
	snapshots := map[[2]string]*spec.TableSnapshot{{"public", "users"}: snap}

	var (
		gotFreshLen int
		gotFullLen  int
		gotZeroLen  int
		gotSnap     *spec.TableSnapshot
		gotReq      *MetadataRequest
	)

	session := &pgEnrichmentSession{
		request:     req,
		statements:  stmts,
		freshPrefix: 2,
		snapshots:   snapshots,
	}
	passes := []pgEnrichmentPass{
		pgStatementsPass("fresh_probe", pgScopeFreshPrefix, func(_ context.Context, r *MetadataRequest, s []spec.Statement) error {
			gotReq = r
			gotFreshLen = len(s)
			return nil
		}),
		pgSnapshotStatementsPass("snap_probe", pgScopeFullBatch, func(_ context.Context, _ *MetadataRequest, s []spec.Statement, m map[[2]string]*spec.TableSnapshot) error {
			gotFullLen = len(s)
			gotSnap = m[[2]string{"public", "users"}]
			return nil
		}),
	}
	if err := runPGEnrichmentPasses(context.Background(), session, passes); err != nil {
		t.Fatalf("runPGEnrichmentPasses: %v", err)
	}
	if gotReq != req || gotFreshLen != 2 || gotFullLen != 3 || gotSnap != snap {
		t.Fatalf("adapter forwarding mismatch: req=%v freshLen=%d fullLen=%d snap=%v", gotReq == req, gotFreshLen, gotFullLen, gotSnap == snap)
	}

	zeroSession := &pgEnrichmentSession{request: req, statements: stmts, freshPrefix: 0, snapshots: snapshots}
	zeroPass := pgStatementsPass("zero_probe", pgScopeFreshPrefix, func(_ context.Context, _ *MetadataRequest, s []spec.Statement) error {
		gotZeroLen = len(s)
		return nil
	})
	if err := runPGEnrichmentPasses(context.Background(), zeroSession, []pgEnrichmentPass{zeroPass}); err != nil {
		t.Fatalf("zero-prefix run: %v", err)
	}
	if gotZeroLen != 0 {
		t.Fatalf("zero-prefix slice len = %d, want 0", gotZeroLen)
	}
}

func TestPGEnrichmentSessionTargetStatements(t *testing.T) {
	t.Parallel()

	stmts := []spec.Statement{
		{RawSQL: "SELECT 1"},
		{RawSQL: "SELECT 2"},
		{RawSQL: "SELECT 3"},
	}

	session := &pgEnrichmentSession{
		statements:  stmts,
		freshPrefix: 2,
	}

	fresh := session.targetStatements(pgScopeFreshPrefix)
	if len(fresh) != 2 || fresh[0].RawSQL != "SELECT 1" || fresh[1].RawSQL != "SELECT 2" {
		t.Fatalf("freshPrefix slice = %#v, want first 2 statements", fresh)
	}

	full := session.targetStatements(pgScopeFullBatch)
	if len(full) != 3 || full[2].RawSQL != "SELECT 3" {
		t.Fatalf("fullBatch slice = %#v, want all 3 statements", full)
	}

	// Clamping guards for boundary prefix values and invalid/nil cases.
	zeroSession := &pgEnrichmentSession{statements: stmts, freshPrefix: 0}
	if got := zeroSession.targetStatements(pgScopeFreshPrefix); len(got) != 0 {
		t.Fatalf("zero freshPrefix len = %d, want 0", len(got))
	}

	negSession := &pgEnrichmentSession{statements: stmts, freshPrefix: -1}
	if got := negSession.targetStatements(pgScopeFreshPrefix); len(got) != 0 {
		t.Fatalf("negative freshPrefix len = %d, want 0", len(got))
	}

	overSession := &pgEnrichmentSession{statements: stmts, freshPrefix: 10}
	if got := overSession.targetStatements(pgScopeFreshPrefix); len(got) != 3 {
		t.Fatalf("overflow freshPrefix len = %d, want 3", len(got))
	}

	if got := session.targetStatements(pgPassScope(99)); got != nil {
		t.Fatalf("unknown scope = %#v, want nil", got)
	}

	var nilSession *pgEnrichmentSession
	if got := nilSession.targetStatements(pgScopeFullBatch); got != nil {
		t.Fatalf("nil session = %#v, want nil", got)
	}
}

func TestRunPGEnrichmentPassesShortCircuitsAndForwardsCanceledContext(t *testing.T) {
	t.Parallel()

	sentinel := errors.New("pass failure")
	var executed []string
	passes := []pgEnrichmentPass{
		{
			name:  "first",
			scope: pgScopeFreshPrefix,
			run: func(ctx context.Context, session *pgEnrichmentSession) error {
				executed = append(executed, "first")
				return nil
			},
		},
		{
			name:  "second_fails",
			scope: pgScopeFullBatch,
			run: func(ctx context.Context, session *pgEnrichmentSession) error {
				executed = append(executed, "second_fails")
				return sentinel
			},
		},
		{
			name:  "third_skipped",
			scope: pgScopeFreshPrefix,
			run: func(ctx context.Context, session *pgEnrichmentSession) error {
				executed = append(executed, "third_skipped")
				return nil
			},
		},
	}

	err := runPGEnrichmentPasses(context.Background(), &pgEnrichmentSession{}, passes)
	if err != sentinel {
		t.Fatalf("err = %v, want exact sentinel %v", err, sentinel)
	}
	if len(executed) != 2 || executed[0] != "first" || executed[1] != "second_fails" {
		t.Fatalf("executed passes = %v, want [first second_fails]", executed)
	}

	// Runner leaves cancellation handling with each pass (preserving prior metadata.go semantics).
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	var sawCanceled bool
	err = runPGEnrichmentPasses(canceledCtx, &pgEnrichmentSession{}, []pgEnrichmentPass{{
		name:  "canceled_probe",
		scope: pgScopeFreshPrefix,
		run: func(ctx context.Context, _ *pgEnrichmentSession) error {
			sawCanceled = errors.Is(ctx.Err(), context.Canceled)
			return nil
		},
	}})
	if err != nil || !sawCanceled {
		t.Fatalf("expected canceled context forwarded directly to pass: err=%v sawCanceled=%v", err, sawCanceled)
	}
}
