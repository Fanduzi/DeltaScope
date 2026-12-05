package audit

import (
	"context"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type pgPassScope uint8

const (
	// pgScopeFreshPrefix restricts a pass to enriched[:freshPrefix], stopping
	// before the first statement whose cluster-wide catalog identity could be
	// affected by earlier unapplied DDL or parse failures.
	pgScopeFreshPrefix pgPassScope = iota
	// pgScopeFullBatch runs a pass over all enriched statements; each pass
	// still honors per-statement target-catalog invalidations applied by
	// invalidateStalePGTargetCatalogs.
	pgScopeFullBatch
)

// pgEnrichmentSession carries the shared state for one PostgreSQL metadata
// enrichment pass sequence, including minimal prospective table-existence state.
type pgEnrichmentSession struct {
	request     *MetadataRequest
	statements  []spec.Statement
	freshPrefix int
	snapshots   map[[2]string]*spec.TableSnapshot
	prospective *pgProspectiveState
}

func (s *pgEnrichmentSession) targetStatements(scope pgPassScope) []spec.Statement {
	if s == nil {
		return nil
	}
	switch scope {
	case pgScopeFreshPrefix:
		prefix := s.freshPrefix
		if prefix < 0 {
			prefix = 0
		}
		if prefix > len(s.statements) {
			prefix = len(s.statements)
		}
		return s.statements[:prefix]
	case pgScopeFullBatch:
		return s.statements
	default:
		return nil
	}
}

type pgEnrichmentPass struct {
	name  string
	scope pgPassScope
	run   func(context.Context, *pgEnrichmentSession) error
}

func pgStatementsPass(
	name string,
	scope pgPassScope,
	fn func(context.Context, *MetadataRequest, []spec.Statement) error,
) pgEnrichmentPass {
	return pgEnrichmentPass{
		name:  name,
		scope: scope,
		run: func(ctx context.Context, session *pgEnrichmentSession) error {
			return fn(ctx, session.request, session.targetStatements(scope))
		},
	}
}

func pgSnapshotStatementsPass(
	name string,
	scope pgPassScope,
	fn func(context.Context, *MetadataRequest, []spec.Statement, map[[2]string]*spec.TableSnapshot) error,
) pgEnrichmentPass {
	return pgEnrichmentPass{
		name:  name,
		scope: scope,
		run: func(ctx context.Context, session *pgEnrichmentSession) error {
			return fn(ctx, session.request, session.targetStatements(scope), session.snapshots)
		},
	}
}

// pgEnrichmentPasses declares the exact PostgreSQL catalog-enrichment pipeline
// in execution order. Order and scope are behavior-critical contracts:
//   - Passes 0..43 run on the fresh prefix before earlier DDL or parse failures.
//   - Passes 44..51 run on the full batch using per-target invalidated metadata.
//   - Pass 52 (drop_column_dependencies) runs last on the fresh prefix.
var pgEnrichmentPasses = []pgEnrichmentPass{
	pgStatementsPass("check_qualified_references", pgScopeFreshPrefix, enrichPGCheckQualifiedReferences),
	pgStatementsPass("check_integers", pgScopeFreshPrefix, enrichPGCheckIntegers),
	pgStatementsPass("partition_constraints", pgScopeFreshPrefix, enrichPGPartitionConstraints),
	pgStatementsPass("operator_changes", pgScopeFreshPrefix, enrichPGOperatorChanges),
	pgStatementsPass("type_changes", pgScopeFreshPrefix, enrichPGTypeChanges),
	pgStatementsPass("composite_types", pgScopeFreshPrefix, enrichPGCompositeTypes),
	pgStatementsPass("enums", pgScopeFreshPrefix, enrichPGEnums),
	pgStatementsPass("create_schemas", pgScopeFreshPrefix, enrichPGCreateSchemas),
	pgStatementsPass("collation_change", pgScopeFreshPrefix, enrichPGCollationChange),
	pgStatementsPass("foreign_table_changes", pgScopeFreshPrefix, enrichPGForeignTableChanges),
	pgStatementsPass("wrapper_changes", pgScopeFreshPrefix, enrichPGWrapperChanges),
	pgStatementsPass("sequence_changes", pgScopeFreshPrefix, enrichPGSequenceChanges),
	pgStatementsPass("policy_changes", pgScopeFreshPrefix, enrichPGPolicyChanges),
	pgStatementsPass("text_search_changes", pgScopeFreshPrefix, enrichPGTextSearchChanges),
	pgStatementsPass("collation_refresh", pgScopeFreshPrefix, enrichPGCollationRefresh),
	pgStatementsPass("operator_families", pgScopeFreshPrefix, enrichPGOperatorFamilies),
	pgStatementsPass("index_includes", pgScopeFreshPrefix, enrichPGIndexIncludes),
	pgStatementsPass("index_opclasses", pgScopeFreshPrefix, enrichPGIndexOpclasses),
	pgStatementsPass("publication_changes", pgScopeFreshPrefix, enrichPGPublicationChanges),
	pgStatementsPass("subscription_changes", pgScopeFreshPrefix, enrichPGSubscriptionChanges),
	pgStatementsPass("language_declarations", pgScopeFreshPrefix, enrichPGLanguageDeclarations),
	pgStatementsPass("grant_declarations", pgScopeFreshPrefix, enrichPGGrantDeclarations),
	pgStatementsPass("index_destinations", pgScopeFreshPrefix, enrichPGIndexDestinations),
	pgStatementsPass("index_options", pgScopeFreshPrefix, enrichPGIndexOptions),
	pgStatementsPass("index_attachments", pgScopeFreshPrefix, enrichPGIndexAttachments),
	pgStatementsPass("create_storage", pgScopeFreshPrefix, enrichPGCreateStorage),
	pgStatementsPass("create_typed", pgScopeFreshPrefix, enrichPGCreateTyped),
	pgStatementsPass("create_destinations", pgScopeFreshPrefix, enrichPGCreateDestinations),
	pgStatementsPass("create_column_types", pgScopeFreshPrefix, enrichPGCreateColumnTypes),
	pgSnapshotStatementsPass("create_foreign_keys", pgScopeFreshPrefix, enrichPGCreateForeignKeys),
	pgStatementsPass("create_sources", pgScopeFreshPrefix, enrichPGCreateSources),
	pgStatementsPass("create_default_partitions", pgScopeFreshPrefix, enrichPGCreateDefaultPartitions),
	pgStatementsPass("create_view_targets", pgScopeFreshPrefix, enrichPGCreateViewTargets),
	pgStatementsPass("view_defaults", pgScopeFreshPrefix, enrichPGViewDefaults),
	pgStatementsPass("materialized_view_extensions", pgScopeFreshPrefix, enrichPGMaterializedViewExtensions),
	pgStatementsPass("view_owners", pgScopeFreshPrefix, enrichPGViewOwners),
	pgStatementsPass("view_namespaces", pgScopeFreshPrefix, enrichPGViewNamespaces),
	pgStatementsPass("drop_views", pgScopeFreshPrefix, enrichPGDropViews),
	pgSnapshotStatementsPass("destructive_table_relations", pgScopeFreshPrefix, enrichPGDestructiveTableRelations),
	pgStatementsPass("refresh_materialized_views", pgScopeFreshPrefix, enrichPGRefreshMaterializedViews),
	pgStatementsPass("bulk_tablespaces", pgScopeFreshPrefix, enrichPGBulkTablespaces),
	pgStatementsPass("column_traversal", pgScopeFreshPrefix, enrichPGColumnTraversal),
	pgStatementsPass("drop_constraint_references", pgScopeFreshPrefix, enrichPGDropConstraintReferences),
	pgSnapshotStatementsPass("foreign_key_references", pgScopeFreshPrefix, enrichPGForeignKeyReferences),
	pgStatementsPass("constraint_using_indexes", pgScopeFullBatch, enrichPGConstraintUsingIndexes),
	pgStatementsPass("replica_identity_indexes", pgScopeFullBatch, enrichPGReplicaIdentityIndexes),
	pgStatementsPass("table_tablespaces", pgScopeFullBatch, enrichPGTableTablespaces),
	pgStatementsPass("table_access_methods", pgScopeFullBatch, enrichPGTableAccessMethods),
	pgStatementsPass("table_persistence", pgScopeFullBatch, enrichPGTablePersistence),
	pgStatementsPass("table_namespaces", pgScopeFullBatch, enrichPGTableNamespaces),
	pgStatementsPass("table_owners", pgScopeFullBatch, enrichPGTableOwners),
	pgStatementsPass("column_types", pgScopeFullBatch, enrichPGColumnTypes),
	pgStatementsPass("drop_column_dependencies", pgScopeFreshPrefix, enrichPGDropColumnDependencies),
}

func enrichPostgreSQLMetadata(
	ctx context.Context,
	request *MetadataRequest,
	enriched []spec.Statement,
	failures []parseFailure,
	snapshots map[[2]string]*spec.TableSnapshot,
) error {
	freshPrefix := invalidateStalePGTargetCatalogs(enriched, failures)
	requestSchema := ""
	if request != nil {
		requestSchema = request.Schema
	}
	session := &pgEnrichmentSession{
		request:     request,
		statements:  enriched,
		freshPrefix: freshPrefix,
		snapshots:   snapshots,
		prospective: newPGProspectiveState(requestSchema, snapshots),
	}
	if err := runPGEnrichmentPasses(ctx, session, pgEnrichmentPasses); err != nil {
		return err
	}
	applyPGProspectiveState(session, failures)
	return nil
}

func enrichPostgreSQLOfflineProspectiveState(
	request *MetadataRequest,
	statements []spec.Statement,
	failures []parseFailure,
) []spec.Statement {
	if len(statements) == 0 {
		return statements
	}
	enriched := make([]spec.Statement, len(statements))
	copy(enriched, statements)
	requestSchema := ""
	if request != nil {
		requestSchema = request.Schema
	}
	session := &pgEnrichmentSession{
		request:     request,
		statements:  enriched,
		prospective: newPGProspectiveState(requestSchema, nil),
	}
	applyPGProspectiveState(session, failures)
	return enriched
}

func runPGEnrichmentPasses(ctx context.Context, session *pgEnrichmentSession, passes []pgEnrichmentPass) error {
	for _, pass := range passes {
		if err := pass.run(ctx, session); err != nil {
			return err
		}
	}
	return nil
}
