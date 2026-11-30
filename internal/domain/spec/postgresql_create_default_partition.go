package spec

// PGCreateDefaultPartition binds an explicitly qualified destination and parent.
type PGCreateDefaultPartition struct {
	Target, Parent PGDestructiveTableTarget
	IfNotExists    bool
}

// PGCreateDefaultPartitionState carries direct catalog premises, not a prospective definition.
type PGCreateDefaultPartitionState struct {
	Target, Parent                                       PGDestructiveTableTarget
	SchemaExists, TargetExists                           bool
	ParentKind, ParentPersistence, Strategy, DefaultSlot string
}

// PGCreateDefaultPartitionLookup plans one exact PostgreSQL catalog read.
func PGCreateDefaultPartitionLookup(s Statement) *ObjectLookupRequest {
	if s.Dialect != DialectPostgreSQL || s.Kind != KindDDL || s.Unsupported != nil || s.DDL == nil ||
		s.DDL.Operation != DDLOperationCreateDefaultPartition || s.DDL.PGCreateDefaultPartition == nil {
		return nil
	}
	decl := s.DDL.PGCreateDefaultPartition
	if !decl.Target.Qualified() || !decl.Parent.Qualified() {
		return nil
	}
	return &ObjectLookupRequest{Type: "pg_create_default_partition", Schema: decl.Target.Table.Schema,
		Name: decl.Target.Table.Name, PGDestructiveTargets: []PGDestructiveTableTarget{decl.Parent}}
}
