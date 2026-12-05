// Package deltascope exposes the stable public Go SDK for DeltaScope.
//
// DeltaScope statically analyzes DDL and DML statements (offline or with
// optional live metadata via [MetadataProvider]) and evaluates read-only
// [QueryAccessRequest] admissibility and physical object requirements via
// [AnalyzeQueryAccess] or a caller-owned [OnlineQueryAccessSession].
//
// Defense in depth: DeltaScope performs static analysis only. It never
// executes analyzed SQL and is not a runtime authorization engine.
package deltascope
