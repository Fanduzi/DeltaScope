// Package audit orchestrates audit use cases at the application layer.
package audit

import (
	"context"
	"fmt"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// tableKnowledge is the per-table knowledge class inside one audit request.
// never-touched means the provider was not consulted yet; unknown means facts
// are unusable (provider absent or silent, earlier statement invalidated them,
// or a parse failure earlier in the batch contaminated the batch); absent and
// present are definite existence facts. unknown must never be conflated with
// absent — an unknown table may still exist.
type tableKnowledge int

const (
	tableNeverTouched tableKnowledge = iota
	tableUnknown
	tableAbsent
	tablePresent
)

// batchTableKey identifies one table fact slot inside a request as a
// structured (dialect, schema, table) triple. Schema is the effective
// statement schema — an explicit qualifier wins, the request schema is only
// the fallback — so qualified and unqualified names can never collide, and
// the key always names the fact actually consulted.
type batchTableKey struct {
	dialect spec.Dialect
	schema  string
	table   string
}

// batchTableEntry is the owned knowledge record for one table. shape holds a
// deep copy of the provider snapshot or the derived create shape; it is never
// aliased into statements — rules receive projections (copies) instead.
// A nil shape means "present but every member collection is unknown"
// (derived incomplete); a non-nil shape keeps each collection exactly as
// provided or derived — nil Columns marks a withheld column set, while
// PrimaryKey/Indexes/Constraints keep their provider meaning (loaded,
// absent/empty). state records existence knowledge while shape records
// member knowledge, keeping existence separate from completeness.
// displaySchema/displayTable keep the effective identity's casing for
// projections; the map key lowercases for identity matching.
type batchTableEntry struct {
	state         tableKnowledge
	shape         *spec.TableSnapshot
	displaySchema string
	displayTable  string
	notView       bool
}

// batchState owns ordered prospective table facts for one audit request. It is
// function-local to the enrichment pass: entries are built lazily from the
// provider on first touch and updated by conditional-success transitions, so
// request-local facts can never leak between audits and provider reads can
// never overwrite derived state once an entry exists.
type batchState struct {
	provider MetadataProvider
	dialect  spec.Dialect
	schema   string
	entries  map[batchTableKey]*batchTableEntry
	// tempEntries holds the session-local temporary-table namespace. A
	// batch models one session: temp objects exist only when a statement
	// created them, so a never-touched slot is provably empty and a
	// same-named persistent entry is never shadowed into unreachability —
	// both slots coexist and bindings pick the right one per reference.
	tempEntries  map[batchTableKey]*batchTableEntry
	contaminated bool
	// invalidatedSchemas holds schema scopes already dropped or altered by an
	// in-batch statement — a later provider read under them would return
	// stale pre-batch facts, so resolve must answer unknown instead.
	invalidatedSchemas map[string]struct{}
	// schemaEntries holds the batch's ordered knowledge of each schema
	// identity a schema-scoped statement named or a lazy resolve answered —
	// present/absent/unknown plus proven default attributes. It is the
	// namespace gate every later table identity resolves through
	// (T17/#96).
	schemaEntries map[string]*batchSchemaEntry
	// schemaResolver, when set, is the enrich-loop's objectCache-backed
	// schema lookup: every schema name resolves through the same
	// once-per-request cache Metadata.Objects uses, so a schema op and its
	// ordered binding never ask the provider twice. Nil falls back to the
	// provider's ObjectResolver directly.
	schemaResolver func(ctx context.Context, name string) (*spec.ObjectSnapshot, error)
	// afterBindObserve and afterApplyObserve, when set, fire per
	// statement at the two real internal lifecycle seams — after the
	// statement's bind/adjudication attachment completes and before its
	// apply, then immediately after that statement's own apply — so a
	// test witness can copy metadata at the true post-bind/pre-apply
	// and post-own-apply timepoints rather than approximating them from
	// outside the loop. Both are nil in production and never affect
	// behavior (T26-SERVER-ALTER-EXECUTION-01 R3-B).
	afterBindObserve  func(i int, stmt *spec.Statement)
	afterApplyObserve func(i int, stmt *spec.Statement)
	// sequenceEntries holds the batch's ordered knowledge of each sequence
	// identity a sequence-lifecycle statement named — present/absent/unknown
	// plus the proven definition parameter set. Schema gates and invalidation
	// apply exactly like tables (T21/#100).
	sequenceEntries map[sequenceKey]*batchSequenceEntry
	// sequenceResolver, when set, is the enrich-loop's objectCache-backed
	// sequence lookup — same once-per-request identity cache as
	// Metadata.Objects. Nil falls back to the provider's ObjectResolver.
	sequenceResolver func(ctx context.Context, lookup spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error)
	// resourceGroupEntries holds the batch's ordered knowledge of each
	// TiDB resource-group identity — present/absent/unknown plus the
	// proven definition. Groups are globally namespaced (T22/#101).
	resourceGroupEntries map[string]*batchResourceGroupEntry
	// resourceGroupResolver, when set, is the same once-per-request
	// objectCache-backed lookup as sequenceResolver — a resource-group
	// read never asks the provider twice. Nil falls back to the
	// provider's ObjectResolver.
	resourceGroupResolver func(ctx context.Context, lookup spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error)
	// mysqlResourceGroupEntries holds the batch's ordered knowledge of
	// each MySQL resource-group identity — a parallel of the TiDB
	// registry under the version capability premise (T24/#103).
	mysqlResourceGroupEntries map[string]*batchMySQLResourceGroupEntry
	// tablespaceEntries holds the batch's ordered knowledge of MySQL
	// tablespace identities — globally namespaced objects keyed by
	// lowercase name (T25/#104).
	tablespaceEntries map[string]*batchTablespaceEntry
	// mysqlResourceGroupResolver is the same once-per-request
	// objectCache-backed lookup as resourceGroupResolver for the MySQL
	// family. Nil falls back to the provider's ObjectResolver.
	mysqlResourceGroupResolver func(ctx context.Context, lookup spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error)
	// tablespaceResolver is the same once-per-request objectCache-backed
	// lookup for the MySQL tablespace family (T25/#104). Nil falls back
	// to the provider's ObjectResolver.
	tablespaceResolver func(ctx context.Context, lookup spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error)
	// mysqlServerResolver is the same once-per-request objectCache-backed
	// lookup for the MySQL SERVER family (T26/#105 provider round). Nil
	// falls back to the provider's ObjectResolver.
	mysqlServerResolver func(ctx context.Context, lookup spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error)
	// mysqlSRSResolver is the same once-per-request objectCache-backed
	// lookup for the MySQL spatial reference system family (T26/#105
	// provider round). Nil falls back to the provider's ObjectResolver.
	mysqlSRSResolver func(ctx context.Context, lookup spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error)
	// srsDepsReader is the ordered channel's deps-only read — a direct,
	// deliberately uncached forwarder onto the request's own provider,
	// re-wired every enrich call and set only while the provider itself
	// satisfies MySQLSRSDependencyReader (capability is judged on the
	// provider, never a request-level adapter; a plain ObjectResolver
	// does not imply it). Nil means ordered consumption is unavailable
	// and the statement takes the existing full resolver path
	// (T26-SRS-DROP-ORDERED-PUBLICATION-EXECUTION-01).
	srsDepsReader func(ctx context.Context, srid uint32) (*spec.SRSDependencyFact, error)
	// applyStmtIndex is the index of the statement currently inside
	// apply — set by the enrich loop before each own-apply so the SRS
	// ordered channel can record the producer's statement index within
	// its enrich call (T26-SRS-DROP-ORDERED-PUBLICATION-EXECUTION-01).
	applyStmtIndex int
	// srsOrdered holds the ordered channel's proven-absence entries —
	// one per authored uint32 SRID, minted by an A arm's own-apply.
	// Entries are internal provenance, never a second catalog: a
	// same-SRID stale mint flips an existing entry's barrier while
	// keeping the first producer's attribution (keep, never delete),
	// and every reachable state satisfies
	// entry.barrier ⇒ srsExistenceStale[entry.srid]
	// (T26-SRS-DROP-ORDERED-PUBLICATION-EXECUTION-01).
	srsOrdered map[uint32]*srsOrderedEntry
	// srsExistencePresent records per-SRID proven-presence mints —
	// the CREATE family's own-apply writes it on arms whose
	// post-state is certainly present (OR REPLACE on a proven-present
	// SRID — the object exists whatever the replacement does — and a
	// fully-discharged create arm); a stale mint kills it
	// (T26-SRS-CREATE-PUBLICATION-01 frozen F-8).
	srsExistencePresent map[uint32]bool
	// alterInstanceMutated marks that an earlier batch statement ran
	// the ALTER INSTANCE apply — the instance surface (TLS context,
	// keyring) a later ALTER INSTANCE premise would read may have
	// changed, so the later bind is blocked before reading its own
	// premises (the same contamination contract as the SRS family's
	// batch-effects arm; T26-ALTER-INSTANCE-PUBLICATION-01).
	alterInstanceMutated bool
	// srsExistenceStale records per-SRID existence invalidation — a
	// qualified unproven drop or any boundary SRS lifecycle write may
	// have removed or replaced the catalog row, so a later same-SRID
	// statement must not consume a cached or fresh pre-state answer.
	// Monotonic within a batch; it survives multiple enrich calls on
	// the same state (T26-SRS-DROP-EXECUTION-01).
	srsExistenceStale map[uint32]struct{}
	// srsDepsStale marks the batch-wide dependency-fact invalidation —
	// a spatial-touching table/schema statement may have added,
	// dropped, or retyped a geometry column, so the dependency witness
	// from any earlier read stays non-consumable for every SRID. It
	// never invalidates a still-valid existence answer and never
	// suppresses the catalog reads the contract still requires
	// (T26-SRS-DROP-EXECUTION-01).
	srsDepsStale bool
	// serverEntries holds the SERVER family's ordered identity
	// projections — barrier-only this slice, keyed by the ASCII-fold
	// bucket with the verbatim name kept inside each entry for
	// relation checks (T26-SERVER-DROP-01).
	serverEntries map[string]*batchServerEntry
	// serverWrites records unaudited SERVER writes' authored
	// identities — unknown effects, never consumable facts.
	serverWrites []serverWrite
	// serverChannelTainted marks the whole SERVER ordered channel
	// unresolvable — set by a write whose name identity is unprovable
	// (string-literal spelling); every later statement exits at step 2
	// before the relation scan or any resolver call.
	serverChannelTainted bool
	// serverDropPrivilege is the request-level immutable raw privilege
	// observation — the verbatim account and grant lines read on one
	// provider connection (T26-SERVER-DROP-EXECUTION-01). Nil means
	// the conditional mode or the loader never ran.
	serverDropPrivilege *spec.MySQLServerDropPrivilegeObservation
	// serverDropPrivilegeWitness is the once-per-request derived
	// positive-witness verdict — the observation bound its principal,
	// the in-domain version, and the exact-token SUPER-or-ALL proof at
	// load time; every statement only projects consumable/suppressed
	// over the ordered scope. Stored on the state, never on shared
	// instance facts.
	serverDropPrivilegeWitness bool
	// serverPrivilegeScopeEnded marks the observation's applicable
	// range ended — an earlier authored grant/role statement (or the
	// matching boundary feature) may have revoked the relied-upon
	// grant, so every later statement's premise stays owed.
	serverPrivilegeScopeEnded bool
	// resolvedVersion is the request's already-parsed version fact. Rules read
	// the same fact from statement metadata. apply still receives the original
	// statement, so RENAME COLUMN applicability reads this copy. Nil means the
	// request has no verified version. Online enrichment stores the observed
	// identity and does not fall back to a caller target.
	resolvedVersion *spec.VersionIdentity
	// instanceFacts is the request's observed server-level facts — the
	// ordered state reads only the TiDB clustered-index default mode for
	// declared PK handle derivation; nil means unobserved (offline or
	// provider-less). Stored here so a batch-derived shape answers the
	// session mode the statements actually execute under.
	instanceFacts *spec.InstanceFacts
	// placements is the ordered placement-policy registry — policy
	// existence, bounded attrs, and the proven inbound-reference set the
	// native 8241 drop refusal consults (T20/#99).
	placements map[string]*batchPlacementEntry
	// placementsSeeded marks the one-shot catalog merge: the registry is
	// seeded once from the request's proven PlacementPolicies fact, never
	// re-read mid-batch.
	placementsSeeded bool
	// placementsKnownComplete marks a proven-complete catalog seed — names
	// the registry never saw answer proven-absent rather than unvouched.
	placementsKnownComplete bool
	// rangePlacements is the ordered TiDB range-scope binding map
	// (global/meta → bound policy name); absent keys are unobserved, never
	// proven-unbound (T20/#99).
	rangePlacements map[string]string
	// placementCatalog is the provider's one-shot proven policy catalog
	// (nil = never loaded — unvouched, not empty). It seeds the registry
	// once and is never re-read (T20/#99).
	placementCatalog map[string]*spec.PlacementPolicyFact
}

func newBatchState(dialect spec.Dialect, schema string, provider MetadataProvider) *batchState {
	return &batchState{
		provider:                  provider,
		dialect:                   dialect,
		schema:                    strings.TrimSpace(schema),
		entries:                   make(map[batchTableKey]*batchTableEntry),
		tempEntries:               make(map[batchTableKey]*batchTableEntry),
		invalidatedSchemas:        make(map[string]struct{}),
		schemaEntries:             make(map[string]*batchSchemaEntry),
		sequenceEntries:           make(map[sequenceKey]*batchSequenceEntry),
		resourceGroupEntries:      make(map[string]*batchResourceGroupEntry),
		mysqlResourceGroupEntries: make(map[string]*batchMySQLResourceGroupEntry),
		tablespaceEntries:         make(map[string]*batchTablespaceEntry),
		srsExistenceStale:         make(map[uint32]struct{}),
		srsExistencePresent:       make(map[uint32]bool),
		srsOrdered:                make(map[uint32]*srsOrderedEntry),
	}
}

// orderedStateDialect reports whether the dialect participates in the ordered
// prospective-state pass. PostgreSQL keeps its existing per-statement metadata
// enrichment unchanged in this slice.
func orderedStateDialect(dialect spec.Dialect) bool {
	return dialect == spec.DialectMySQL || dialect == spec.DialectTiDB
}

// effectiveSchema resolves the identity schema one resolver for every use:
// the explicit target qualifier wins, the request schema is the fallback.
// Reads, keys, post-state writes, and invalidation all go through it, so a
// qualified `a.t` can never inherit facts under the request schema.
func (s *batchState) effectiveSchema(schema string, table spec.Table) string {
	if resolved := strings.TrimSpace(table.Schema); resolved != "" {
		return resolved
	}
	if resolved := strings.TrimSpace(schema); resolved != "" {
		return resolved
	}
	return s.schema
}

// keyFor resolves a table to its state key under the effective schema — the
// same schema the provider read was issued against. Dotted names stay whole:
// the table part is never split on "." and the schema part is never inferred
// from a different table's qualifier.
func (s *batchState) keyFor(schema string, table spec.Table) batchTableKey {
	return batchTableKey{
		dialect: s.dialect,
		schema:  strings.ToLower(s.effectiveSchema(schema, table)),
		table:   strings.ToLower(table.Name),
	}
}

// preState returns the projected per-statement snapshot for one target. The
// provider is consulted at most once per key with the effective identity's
// original (un-lowercased) names; a provider error aborts the audit
// unchanged (errors never degrade into evidence gaps). After contamination
// the projection is always nil (unknown) regardless of any earlier cached
// fact.
func (s *batchState) preState(ctx context.Context, schema string, table spec.Table) (*spec.TableSnapshot, error) {
	effective := s.effectiveSchema(schema, table)
	key := s.keyFor(schema, table)
	entry, err := s.resolve(ctx, key, effective, table.Name)
	if err != nil {
		return nil, err
	}
	if s.contaminated || entry.state == tableUnknown {
		return nil, nil
	}
	return projectEntry(key, entry), nil
}

// resolve returns the owned entry for a key, consulting the provider exactly
// once per key per request with the original caller-supplied names. A nil
// provider or a nil snapshot leaves the entry unknown; contamination and
// schema-scope invalidation suppress provider reads for never-touched keys.
func (s *batchState) resolve(ctx context.Context, key batchTableKey, providerSchema, providerTable string) (*batchTableEntry, error) {
	if entry, ok := s.entries[key]; ok {
		return entry, nil
	}
	entry := &batchTableEntry{state: tableUnknown}
	// The schema namespace gates every table identity: a batch-dropped or
	// provider-confirmed-absent schema proves its tables absent without a
	// stale catalog read, a batch-created schema proves untouched tables
	// absent (the batch is the only writer), and an unvouched schema
	// tombstones every identity under it — never trusted silently.
	switch schemaEntry, bound := s.schemaEntries[key.schema]; {
	case bound && schemaEntry.state == schemaAbsent:
		entry.state = tableAbsent
		s.entries[key] = entry
		return entry, nil
	case bound && schemaEntry.state == schemaUnknown:
		s.entries[key] = entry
		return entry, nil
	case bound && schemaEntry.state == schemaPresent && schemaEntry.batchCreated:
		entry.state = tableAbsent
		s.entries[key] = entry
		return entry, nil
	}
	if _, dropped := s.invalidatedSchemas[key.schema]; s.contaminated || s.provider == nil || dropped {
		s.entries[key] = entry
		return entry, nil
	}
	snapshot, err := s.provider.LoadTableSnapshot(ctx, s.dialect, providerSchema, providerTable)
	if err != nil {
		return nil, err
	}
	if snapshot == nil {
		s.entries[key] = entry
		return entry, nil
	}
	entry.displaySchema = providerSchema
	entry.displayTable = providerTable
	entry.shape = cloneTableSnapshot(snapshot)
	// A provider may publish the inbound set only after a successful
	// reverse-edge catalog read. A nil ReferencedBy means that coverage was
	// never attempted, so the cloned shape is unvouched; a non-nil empty or
	// populated slice is the provider's proven answer and must survive.
	// TRUNCATE's 1701 premise still reads batch-proven edges and gaps on an
	// unvouched tail instead of fabricating a proven-empty set.
	if snapshot.Exists {
		entry.state = tablePresent
		if entry.shape.ReferencedBy == nil {
			entry.shape.ReferencedByUnknown = true
		}
	} else {
		entry.state = tableAbsent
	}
	s.entries[key] = entry
	return entry, nil
}

// projectEntry renders one statement-visible snapshot from an owned entry.
// Definite entries return fresh copies — a provider-partial shape keeps its
// independently known members (primary key, indexes, options) while a nil
// Columns still marks the withheld column set. A nil shape (derived
// incomplete) projects existence plus unknown markers on every member
// collection, so rule code distinguishes "set not provided" from an audited
// empty set instead of fabricating absent members.
func projectEntry(key batchTableKey, entry *batchTableEntry) *spec.TableSnapshot {
	displaySchema, displayTable := entry.displaySchema, entry.displayTable
	if displayTable == "" {
		displaySchema, displayTable = key.schema, key.table
	}
	if entry.state == tableAbsent {
		return &spec.TableSnapshot{
			Schema:      displaySchema,
			Table:       &spec.Table{Schema: displaySchema, Name: displayTable},
			Exists:      false,
			Columns:     []spec.Column{},
			Indexes:     []spec.Index{},
			Constraints: []spec.Constraint{},
		}
	}
	if entry.state == tablePresent {
		if entry.shape != nil {
			return cloneTableSnapshot(entry.shape)
		}
		return &spec.TableSnapshot{
			Schema:              displaySchema,
			Table:               &spec.Table{Schema: displaySchema, Name: displayTable},
			Exists:              true,
			PrimaryKeyUnknown:   true,
			IndexesUnknown:      true,
			ConstraintsUnknown:  true,
			ReferencedByUnknown: true,
		}
	}
	return nil
}

// apply records the conditional post-state of one statement after its
// pre-state was captured. Unsupported or executable-but-unmodeled effects are
// settled before kind dispatch so an EXECUTE, admin statement, or unbound
// side effect can never pass through as a no-op: bound table targets
// invalidate, bound schema scopes invalidate the scope, and an unresolvable
// effect contaminates the batch. After that gate only the frozen transitions
// derive structure — a fully audited plain CREATE TABLE, an ALTER made of
// exactly one plain ADD COLUMN, an ALTER made of exactly one ordinary
// single-column MODIFY inside the frozen type template, a fully audited
// standalone CREATE INDEX, and a single-pair RENAME bounded by the frozen
// endpoint-existence table, and a single-target DROP bounded by the frozen
// drop state table — plus stat-clearing TRUNCATE/DML pass-through. Everything
// else (multi-action ALTER, unaudited aspects, multi-pair or multi-target
// effects) invalidates its bound targets because the real effect is not
// modeled honestly. A non-template MODIFY or DROP COLUMN invalidates every
// named table identity and already-loaded dependents of those identities. A
// precise replacement is withheld when a loaded foreign key cannot be
// recomputed. A dependency-free DROP COLUMN removes only that column. A statement
// whose structural premise is already known-broken (duplicate plain ADD,
// index on a confirmed-absent table) invalidates its target rather than
// fabricating the success shape. Contaminated batches derive nothing.
// The destination read inside renamePair may fail; provider errors propagate
// before any post-state is published.
func (s *batchState) apply(ctx context.Context, statement spec.Statement) error {
	if s.contaminated {
		return nil
	}
	// Spatial-touching classification (T26-SRS-DROP-EXECUTION-01
	// D3): a non-SRS statement whose modeled effect may write a
	// geometry-column or SRID fact mints the batch-wide dependency
	// staleness — inert shapes mint nothing, and the SRS family is
	// out of scope here (its own rule governs existence staleness).
	if s.spatialTouching(statement) {
		s.srsDepsStale = true
	}
	if definitionLifecyclePreservesTableState(statement) {
		return ctx.Err()
	}
	if statement.DDL != nil && statement.DDL.Server != nil {
		// SERVER statements route to their own ordered channel —
		// audited drops leave the unproven barrier and unaudited forms
		// leave write records / channel taint (T26-SERVER-DROP-01). The
		// family never enters the tracked schema/table model.
		return s.applyServerStatement(ctx, statement)
	}
	if statement.DDL != nil && statement.DDL.Operation == spec.DDLOperationDropTable {
		return s.applyDropTable(ctx, statement)
	}
	if s.dialect == spec.DialectTiDB && statement.Unsupported == nil &&
		statement.DDL != nil && statement.DDL.Operation == spec.DDLOperationCreateTable &&
		statement.DDL.PartitionType == "range" &&
		spec.HasSubpartitionDeclaration(statement.DDL) && isTiDB85(s.resolvedVersion) {
		// The verified TiDB 8.5.0 CREATE TABLE RANGE shape: the ignored
		// subpartition axis is a bounded aspect boundary, so the normal
		// transitions run on an owned copy with the concealed primary
		// member names restored. The original statement and its
		// structural markers stay untouched (T20-R4).
		return s.apply(ctx, normalizeIgnoredSubpartition(statement))
	}
	if statement.Unsupported != nil {
		if statement.DDL != nil && statement.DDL.View != nil &&
			statement.Unsupported.Reason == spec.UnsupportedVendorBoundaryReason {
			return nil
		}
		// A vendor-boundary statement never executes on this dialect (the
		// product lacks the feature — TiDB CTAS 1105, TiDB procedures,
		// MySQL-side TiDB extensions). Its pre-state is provably unchanged
		// and must not tombstone facts a refusal kept.
		if statement.Unsupported.Reason == spec.UnsupportedVendorBoundaryReason &&
			statement.Unsupported.Feature == "create_table_select" {
			// TiDB CREATE TABLE ... SELECT is a probe-proven engine refusal
			// (1105): the statement never runs, so its pre-state stands. Other
			// vendor-boundary surfaces are not whitelisted — fulltext/spatial
			// indexes can land degraded objects, procedures/bindings/admin
			// forms may execute, and none were probed for refusal here.
			return nil
		}
		// A recognized-but-unsupported statement has no bounded effect. Bound
		// table targets invalidate; a bound schema scope invalidates the
		// scope; an unresolvable scope contaminates the batch — it must not
		// pass through as a no-op and let stale facts satisfy later checks.
		// A DROP COLUMN inside that statement still uses the shared affected
		// set, so a loaded dependent is not left behind by the generic path.
		if dropColumnStatement(statement) {
			return s.applyDropColumn(ctx, statement, firstDropColumnAlter(statement.DDL), statement.DDL.TableTargets())
		}
		if strings.HasPrefix(statement.Unsupported.Feature, "alter_instance") {
			// ALTER INSTANCE mutates instance runtime state — it can
			// never touch a tracked schema/table fact, so the batch is
			// provably unchanged rather than contaminated (T26/#105).
			return nil
		}
		if statement.DDL != nil && statement.DDL.SpatialReference != nil {
			// Spatial reference systems are instance-global objects —
			// they never enter the tracked schema/table model. Whatever
			// the boundary reason, tracked facts provably stand, so the
			// statement neither executes on the tracked surface nor
			// contaminates the batch (T26/#105). SERVER statements are
			// already routed to their own ordered channel above. The
			// boundary lifecycle write still mints the authored SRID's
			// existence staleness: a CREATE, CREATE OR REPLACE, or
			// gated DROP may have written the catalog row, so a later
			// same-SRID statement cannot consume a stale answer
			// (T26-SRS-DROP-EXECUTION-01).
			// The shared mint keeps the stale flag, the present mint,
			// and the ordered barrier coherent (kept, never deleted,
			// so first-producer provenance survives).
			s.mintSRSExistenceStale(statement.DDL.SpatialReference.SRID)
			return nil
		}
		if statement.DDL != nil && statement.DDL.Tablespace != nil {
			switch statement.Unsupported.Reason {
			case spec.UnsupportedVendorBoundaryReason:
				if s.dialect == spec.DialectTiDB {
					// Under TiDB the whole tablespace family is a proven
					// vendor refusal — the statement never executes, so
					// the pre-state stands (the create_table_select
					// refusal contract above, applied to the family).
					return nil
				}
				// A MySQL engine boundary (NDB/logfile group) may still
				// execute on its own family — its effect on the InnoDB
				// registry is unmodeled, so the batch stays fail-closed
				// through the generic contamination path below.
			case spec.UnsupportedUnauditedReason:
				// ALTER UNDO TABLESPACE ... SET ACTIVE|INACTIVE mutates
				// only the undo runtime state — a member the model never
				// tracks — so the tracked existence/kind/occupancy facts
				// provably stand. The tablespace transition owns the
				// bounded effect instead of contaminating the batch.
				return s.applyTablespaceStatement(ctx, statement)
			}
		}
		if targets := boundTargets(statement); len(targets) > 0 {
			if statement.DDL != nil {
				s.invalidateDropIdentities(statement.DDL)
			} else {
				s.invalidateAll(targets)
			}
			return nil
		}
		if scope := schemaScopeName(statement.DDL); scope != "" {
			s.invalidateSchema(scope)
			return nil
		}
		s.contaminated = true
		return nil
	}
	if statement.Kind != spec.KindDDL || statement.DDL == nil {
		return s.applyDMLMutation(ctx, statement)
	}
	ddl := statement.DDL
	if (ddl.Operation == spec.DDLOperationCreateTable || ddl.Operation == spec.DDLOperationAlterTable) &&
		len(s.authoredSequenceRefUses(statement)) > 0 {
		// Authored column-default sequence references reconcile against the
		// owner's landed state on every exit — proven landings and proven
		// refusals need nothing, undecidable owners (tombstoned shapes,
		// unsupported transitions, unproven drops) unvouch the targets'
		// completeness (T21-R1 B2).
		defer s.reconcileSequenceRefUses(statement)
	}
	if ddl.Operation == spec.DDLOperationAlterTable && statement.Metadata != nil &&
		statement.Metadata.TargetTable != nil && statement.Metadata.TargetTable.Exists &&
		statement.Metadata.TargetTable.RelationKind == "view" && !statement.Metadata.TargetTable.Temporary {
		return nil
	}
	// The shared advanced-column assessment gates state publication,
	// independently of policy switches. A provably rejected transition must
	// not keep the prior shape reusable as a success fact, and a structurally
	// ambiguous advanced transition must not publish an ordinary shape: both
	// tombstone the affected identities plus their loaded dependents through
	// the same publication seam as the legacy non-precise paths. Dep-scope
	// uncertainty alone stays on the legacy per-action publications, which
	// already withhold success shapes. The cancellation check precedes any
	// publication from this gate.
	if err := ctx.Err(); err != nil {
		return err
	}
	assessment := spec.AssessAdvancedColumns(statement)
	indexAssessment := spec.AssessAdvancedIndexes(statement)
	if assessment.InvalidTransition || indexAssessment.InvalidTransition ||
		(assessment.UnresolvedTransition && len(assessment.Features) > 0) ||
		(indexAssessment.UnresolvedTransition && len(indexAssessment.Features) > 0) {
		targetKeys := s.modifyTargetKeys(ddl.TableTargets())
		publication := modifyPublication{
			invalidate: append(s.modifyIdentityDependentKeys(targetKeys), targetKeys...),
		}
		// Cancellation is rechecked after the assessment and dependent-set
		// work, immediately before the publication lands.
		if err := ctx.Err(); err != nil {
			return err
		}
		publication.apply(s)
		return nil
	}
	// The placement-policy registry seeds once from the request's proven
	// catalog; seeding before any transition keeps every bind/drop outcome
	// consistent (T20/#99).
	s.seedPlacementCatalog()
	switch ddl.Operation {
	case spec.DDLOperationCreatePlacementPolicy,
		spec.DDLOperationAlterPlacementPolicy,
		spec.DDLOperationDropPlacementPolicy,
		spec.DDLOperationAlterRangePlacement:
		return s.applyPlacementStatement(statement)
	case spec.DDLOperationCreateView, spec.DDLOperationAlterView:
		if ddl.View != nil {
			s.applyView(statement)
			return nil
		}
	case spec.DDLOperationDropView:
		if ddl.View != nil {
			s.applyDropView(statement)
			return nil
		}
	case spec.DDLOperationCreateTable:
		return s.applyCreateTable(ctx, statement)
	case spec.DDLOperationAlterTable:
		return s.applyAlterTable(ctx, statement)
	case spec.DDLOperationCreateIndex:
		s.applyCreateIndex(statement)
	case spec.DDLOperationDropIndex:
		s.applyStandaloneDropIndex(statement)
	case spec.DDLOperationTruncateTable:
		return s.applyTruncateTable(ctx, statement)
	case spec.DDLOperationRenameTable:
		if err := s.applyRenameTable(ctx, statement); err != nil {
			return err
		}
		// TiDB renames sequences through RENAME TABLE — a proven sequence
		// identity moves with the pair, and the old name's facts are revoked
		// (T21/#100).
		s.renameSequencePairs(statement)
		return nil
	case spec.DDLOperationCreateSchema:
		return s.applyCreateSchema(ctx, statement)
	case spec.DDLOperationAlterSchema:
		return s.applyAlterSchema(ctx, statement)
	case spec.DDLOperationDropSchema:
		return s.applyDropSchema(ctx, statement)
	case spec.DDLOperationCreateSequence, spec.DDLOperationAlterSequence,
		spec.DDLOperationDropSequence:
		return s.applySequenceStatement(ctx, statement)
	case spec.DDLOperationCreateResourceGroup, spec.DDLOperationAlterResourceGroup,
		spec.DDLOperationDropResourceGroup:
		if statement.DDL.MySQLResourceGroup != nil {
			return s.applyMySQLResourceGroupStatement(ctx, statement)
		}
		return s.applyResourceGroupStatement(ctx, statement)
	case spec.DDLOperationCreateTablespace, spec.DDLOperationAlterTablespace,
		spec.DDLOperationDropTablespace:
		return s.applyTablespaceStatement(ctx, statement)
	case spec.DDLOperationDropSpatialReferenceSystem, spec.DDLOperationCreateSpatialReferenceSystem:
		return s.applySRSStatement(statement)
	case spec.DDLOperationAlterInstance:
		// The audited ALTER INSTANCE apply mints no post-state (frozen
		// D6: there is no generic instance-state channel — a return
		// code never proves TLS reload or key rotation). It marks the
		// instance surface mutated so a later ALTER INSTANCE bind is
		// blocked before reading premises the statement may have
		// changed (T26-ALTER-INSTANCE-PUBLICATION-01).
		s.alterInstanceMutated = true
		return nil
	case spec.DDLOperationSplitRegion, spec.DDLOperationCompactTable:
		// Neither statement moves a catalog fact: region scatter and
		// replica compaction leave identity, columns, indexes, and every
		// modeled option untouched — refused or executed, the successor
		// is the pre-state (issue #102 T23-R8).
		return nil
	default:
		// No modeled transition: schema-scoped operations invalidate their
		// scope, table-bound operations invalidate their targets.
		if scope := schemaScopeName(ddl); scope != "" {
			s.invalidateSchema(scope)
			return nil
		}
		s.invalidateAll(ddl.TableTargets())
	}
	return nil
}

// definitionLifecyclePreservesTableState reports whether the statement
// is an inert object definition — procedures, functions, and triggers
// whose create/alter/drop lifecycle never mutates table state (T29
// widened the set beyond routines to triggers).
func definitionLifecyclePreservesTableState(statement spec.Statement) bool {
	if !orderedStateDialect(statement.Dialect) || statement.Kind != spec.KindDDL || statement.DDL == nil ||
		statement.ResourceLimit != nil || statement.DML != nil || statement.DDL.Table != nil || len(statement.DDL.Targets) != 0 {
		return false
	}
	switch statement.DDL.Operation {
	case spec.DDLOperationCreateProcedure, spec.DDLOperationDropProcedure, spec.DDLOperationAlterProcedure,
		spec.DDLOperationCreateFunction, spec.DDLOperationDropFunction, spec.DDLOperationAlterFunction,
		spec.DDLOperationCreateTrigger, spec.DDLOperationDropTrigger,
		spec.DDLOperationCreateEvent, spec.DDLOperationAlterEvent, spec.DDLOperationDropEvent:
		return true
	default:
		return false
	}
}

// boundTargets returns the table identities a statement's effect is bound to,
// whichever payload carries them — DDL targets, or DML mutation targets for
// execution-capable non-DDL statements.
func boundTargets(statement spec.Statement) []spec.Table {
	if statement.DDL != nil {
		return statement.DDL.TableTargets()
	}
	if statement.DML != nil {
		return statement.DML.MutationTargetTables()
	}
	return nil
}

// schemaScopeName returns the schema identity bound by a schema-scoped DDL
// operation (DROP/ALTER DATABASE or SCHEMA), or "" when the statement is not
// schema-scoped or its scope cannot be named.
func schemaScopeName(ddl *spec.DDL) string {
	if ddl == nil {
		return ""
	}
	switch ddl.Operation {
	case spec.DDLOperationDropSchema, spec.DDLOperationAlterSchema:
		return strings.TrimSpace(ddl.ObjectName)
	}
	return ""
}

// fullyAuditedStatement reports whether every parsed aspect of the statement
// is consumed by the audit model. Unsupported markers and coverage aspect gaps
// both mean the statement's effect is not bounded enough to model.
func fullyAuditedStatement(dialect spec.Dialect, statement spec.Statement) bool {
	if statement.Unsupported != nil {
		return false
	}
	for _, aspect := range statementCoverageAspects(dialect, statement) {
		// A probed vendor refusal is the audit's answer, not missing
		// analysis — the six TiDB-refused maintenance actions execute
		// nothing, so the ordered pre-state stands unchanged. Every
		// other aspect keeps the statement unproven for state purposes.
		if aspect.Reason == spec.UnsupportedVendorBoundaryReason &&
			aspect.Metadata["aspect"] == "action" {
			if _, refused := tidbVendorRefusedAlterActions[fmt.Sprint(aspect.Metadata["action"])]; refused {
				continue
			}
			// PLACEMENT POLICY under MySQL is the mirror image: a proven
			// vendor refusal (MySQL has no such clause) — the bind
			// transition keeps the exact pre-state (T20/#99).
			if fmt.Sprint(aspect.Metadata["action"]) == "placement_policy" {
				continue
			}
		}
		// A proven vendor-refused table option (TiDB 8200/8233/8232,
		// probed) is the statement's answer — the option transition keeps
		// the pre-state rather than tombstoning it.
		if aspect.Reason == spec.UnsupportedVendorBoundaryReason &&
			aspect.Metadata["aspect"] == "option" {
			continue
		}
		// A vendor-refused temporary clause — GLOBAL TEMPORARY syntax on
		// MySQL, ON COMMIT PRESERVE ROWS on TiDB (8200) — is likewise the
		// statement's answer: it never executes, the pre-state stands.
		if aspect.Reason == spec.UnsupportedVendorBoundaryReason &&
			aspect.Metadata["aspect"] == "temporary" {
			continue
		}
		if aspect.Reason == spec.UnsupportedVendorBoundaryReason &&
			aspect.Metadata["aspect"] == "ttl" {
			continue
		}
		return false
	}
	return true
}

func (s *batchState) invalidateAll(targets []spec.Table) {
	for _, target := range targets {
		key := s.keyFor(s.schema, target)
		s.entries[key] = &batchTableEntry{state: tableUnknown}
		// An unmodeled effect cannot be proven to have missed the session
		// slot either — the temp identity tombstones with the catalog one.
		s.tempEntries[key] = &batchTableEntry{state: tableUnknown}
	}
}

// invalidateSchema marks an entire schema scope unsafe to trust: existing
// entries under it tombstone to unknown, and resolve must answer unknown for
// later first touches — the pre-batch provider facts no longer hold.
func (s *batchState) invalidateSchema(schema string) {
	lower := strings.ToLower(strings.TrimSpace(schema))
	if lower == "" {
		s.contaminated = true
		return
	}
	s.invalidatedSchemas[lower] = struct{}{}
	// An unmodeled effect inside a schema scope also revokes the schema's
	// own ordered answer — whatever identity fact the batch held for it is
	// stale now.
	s.schemaEntries[lower] = &batchSchemaEntry{state: schemaUnknown}
	for key := range s.entries {
		if key.schema == lower {
			s.poisonSequenceRefsFromEntry(s.entries[key])
			s.entries[key] = &batchTableEntry{state: tableUnknown}
		}
	}
	for key := range s.tempEntries {
		if key.schema == lower {
			s.poisonSequenceRefsFromEntry(s.tempEntries[key])
			s.tempEntries[key] = &batchTableEntry{state: tableUnknown}
		}
	}
	for key := range s.sequenceEntries {
		if key.schema == lower {
			// Resolved tombstone: the batch's undecidable answer is final —
			// a later provider read must not revive pre-invalidated state.
			s.sequenceEntries[key] = &batchSequenceEntry{state: sequenceUnknown, resolved: true}
		}
	}
}

// poisonSequenceRefsFromEntry retires the proven inbound edges a table
// carried when its shape becomes undecidable: the columns' sequence
// references might persist or might be gone, so every target they named
// loses reference-set completeness (T21-R1 B2).
func (s *batchState) poisonSequenceRefsFromEntry(entry *batchTableEntry) {
	if entry == nil || entry.shape == nil {
		return
	}
	for _, column := range entry.shape.Columns {
		if column.DefaultExpression == nil {
			continue
		}
		for _, ref := range column.DefaultExpression.SequenceRefs {
			s.poisonSequenceRefTarget(s.sequenceKeyFor(ref))
		}
	}
}

// poisonSequenceRefTarget marks one sequence's inbound set unprovable —
// the batch cannot tell whether an authored or formerly-derived edge still
// exists, so completeness stays unknown instead of collapsing to empty.
func (s *batchState) poisonSequenceRefTarget(key sequenceKey) {
	entry := s.sequenceEntries[key]
	if entry == nil {
		entry = &batchSequenceEntry{state: sequenceUnknown}
		s.sequenceEntries[key] = entry
	}
	entry.refsDiverged = true
}

func (s *batchState) invalidateKey(key batchTableKey) {
	s.poisonSequenceRefsFromEntry(s.entries[key])
	s.entries[key] = &batchTableEntry{state: tableUnknown}
}

// presentIncompleteEntry records a table whose existence was proven but whose
// member collections are entirely unknown (shape nil), under the effective
// identity's casing.
func presentIncompleteEntry(schema, table string) *batchTableEntry {
	return &batchTableEntry{
		state:         tablePresent,
		displaySchema: schema,
		displayTable:  table,
	}
}

// applyDMLMutation clears row and index statistics on mutation targets —
// INSERT/UPDATE/DELETE change row counts without changing structure, so a
// cached table_rows or cardinality must not be blindly reused afterwards.
func (s *batchState) applyDMLMutation(ctx context.Context, statement spec.Statement) error {
	if statement.DML == nil {
		return nil
	}
	for _, target := range statement.DML.MutationTargetTables() {
		ns, entry, key, err := s.bindTarget(ctx, statement, target)
		if ns == namespaceAmbiguous {
			// The temp slot is already unknown; the mutation might have hit the catalog.
			entry, err = s.resolve(ctx, key, s.effectiveSchema(s.schema, target), target.Name)
		}
		if err != nil {
			return err
		}
		if entry != nil && entry.state == tablePresent && entry.shape != nil {
			clearMutationStats(entry.shape)
		}
	}
	return nil
}

// clearMutationStats removes the statistics a mutation can no longer vouch
// for: table row counts, AUTO_INCREMENT counters, and index cardinality.
func clearMutationStats(shape *spec.TableSnapshot) {
	if shape.Options != nil {
		delete(shape.Options, "table_rows")
		delete(shape.Options, "auto_increment")
	}
	if shape.PrimaryKey != nil {
		shape.PrimaryKey.Cardinality = nil
	}
	for i := range shape.Indexes {
		shape.Indexes[i].Cardinality = nil
	}
}

// failureBefore reports whether a parse failure at (line, column) precedes the
// statement's own start position — the boundary where unknown batch content
// may have changed facts no later statement can trust.
func failureBefore(failureLine, failureColumn, statementLine, statementColumn int) bool {
	if failureLine != statementLine {
		return failureLine < statementLine
	}
	return failureColumn <= statementColumn
}

// cloneTableSnapshot deep-copies a provider or derived snapshot so per-
// statement metadata can never alias mutable collections.
func cloneTableSnapshot(in *spec.TableSnapshot) *spec.TableSnapshot {
	if in == nil {
		return nil
	}
	out := *in
	out.View = spec.CloneViewSnapshot(in.View)
	out.PGColumns = in.PGColumns.Clone()
	if in.PGConstraints != nil {
		out.PGConstraints = make([]spec.PGConstraintState, len(in.PGConstraints))
		copy(out.PGConstraints, in.PGConstraints)
	}
	if in.Table != nil {
		table := *in.Table
		out.Table = &table
	}
	if in.Columns != nil {
		out.Columns = make([]spec.Column, len(in.Columns))
		for i, column := range in.Columns {
			out.Columns[i] = cloneColumn(column)
		}
	}
	if in.PrimaryKey != nil {
		pk := cloneIndex(*in.PrimaryKey)
		out.PrimaryKey = &pk
	}
	if in.Indexes != nil {
		out.Indexes = make([]spec.Index, len(in.Indexes))
		for i, index := range in.Indexes {
			out.Indexes[i] = cloneIndex(index)
		}
	}
	if in.Constraints != nil {
		out.Constraints = make([]spec.Constraint, len(in.Constraints))
		for i, constraint := range in.Constraints {
			out.Constraints[i] = cloneConstraint(constraint)
		}
	}
	if in.Options != nil {
		out.Options = make(map[string]string, len(in.Options))
		for name, value := range in.Options {
			out.Options[name] = value
		}
	}
	if in.TTL != nil {
		ttl := *in.TTL
		if in.TTL.Enabled != nil {
			enabled := *in.TTL.Enabled
			ttl.Enabled = &enabled
		}
		out.TTL = &ttl
	}
	if in.Partitioned != nil {
		partitioned := *in.Partitioned
		out.Partitioned = &partitioned
	}
	if in.PartitionType != nil {
		partitionType := *in.PartitionType
		out.PartitionType = &partitionType
	}
	if in.PartitionNames != nil {
		// append(nil, ...) would collapse an observed-empty set back to
		// unobserved — keep the non-nil shape through the clone.
		out.PartitionNames = append([]string{}, in.PartitionNames...)
	}
	if in.PartitionDescriptions != nil {
		out.PartitionDescriptions = append([]string{}, in.PartitionDescriptions...)
	}
	if in.PartitionDefs != nil {
		out.PartitionDefs = spec.ClonePartitionDefs(in.PartitionDefs)
	}
	if in.PartitionPlacements != nil {
		out.PartitionPlacements = make(map[string]string, len(in.PartitionPlacements))
		for member, policy := range in.PartitionPlacements {
			out.PartitionPlacements[member] = policy
		}
	}
	if in.ReferencedBy != nil {
		out.ReferencedBy = append([]spec.Table{}, in.ReferencedBy...)
	}
	return &out
}

func cloneColumn(in spec.Column) spec.Column {
	out := in
	if in.PGGeneration != nil {
		generation := *in.PGGeneration
		generation.Options = append([]spec.SequenceOption(nil), in.PGGeneration.Options...)
		for i, option := range generation.Options {
			if option.Value != nil {
				value := *option.Value
				generation.Options[i].Value = &value
			}
		}
		out.PGGeneration = &generation
	}
	if in.IdentityOptions != nil {
		out.IdentityOptions = make(map[string]any, len(in.IdentityOptions))
		for key, value := range in.IdentityOptions {
			out.IdentityOptions[key] = value
		}
	}
	out.UnextractedOptions = append([]string(nil), in.UnextractedOptions...)
	out.Generated = spec.CloneGeneratedColumn(in.Generated)
	out.DefaultExpression = spec.CloneExpressionFacts(in.DefaultExpression)
	out.DefaultLiteral = spec.CloneLiteralDefaultFacts(in.DefaultLiteral)
	return out
}

func cloneIndex(in spec.Index) spec.Index {
	out := in
	// Post-state members claim the effective visibility fact, never the
	// authored VISIBLE|INVISIBLE attribute — the declaration form belongs
	// to the statement, not the published shape.
	out.VisibilityExplicit = false
	out.Columns = append([]string(nil), in.Columns...)
	out.KeyParts = spec.CloneKeyParts(in.KeyParts)
	out.IncludedColumns = append([]string(nil), in.IncludedColumns...)
	out.UnmodeledOptions = append([]string(nil), in.UnmodeledOptions...)
	if in.Cardinality != nil {
		cardinality := *in.Cardinality
		out.Cardinality = &cardinality
	}
	return out
}

func cloneConstraint(in spec.Constraint) spec.Constraint {
	out := in
	out.Columns = append([]string(nil), in.Columns...)
	out.ReferencedColumns = append([]string(nil), in.ReferencedColumns...)
	out.Expression = spec.CloneExpressionFacts(in.Expression)
	return out
}
