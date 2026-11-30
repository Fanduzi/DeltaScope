package spec

// PGIndexOpclassTarget binds one plain CREATE INDEX key to an explicitly qualified operator class.
type PGIndexOpclassTarget struct {
	Table          PGDestructiveTableTarget
	Column, Method string
	Schema, Name   string
}

// Qualified reports whether both identities are independent of session namespace selection.
func (t PGIndexOpclassTarget) Qualified() bool {
	return t.Table.Qualified() && (PGDestructiveTableTarget{Table: Table{Schema: t.Schema, Name: t.Name}}).Qualified() && t.Column != "" && t.Method != ""
}

// PGIndexOpclassState binds membership and bounded input compatibility to the declaration.
type PGIndexOpclassState struct {
	Target             PGIndexOpclassTarget
	Exists             bool
	InputCompatibility string // compatible, incompatible, or empty when unproved
}

// PGIndexOpclassLookup requests one bound target, key, access method and operator class.
func PGIndexOpclassLookup(s Statement) *ObjectLookupRequest {
	if s.Dialect != DialectPostgreSQL || s.Kind != KindDDL || s.Unsupported != nil || s.DDL == nil ||
		s.DDL.Operation != DDLOperationCreateIndex || s.DDL.PGIndexOpclass == nil {
		return nil
	}
	target := s.DDL.PGIndexOpclass
	if !target.Qualified() {
		return nil
	}
	return &ObjectLookupRequest{Type: "pg_index_opclass", Schema: target.Table.Table.Schema, Name: target.Table.Table.Name,
		Qualifiers: map[string]string{"column": target.Column, "method": target.Method, "opclass_schema": target.Schema, "opclass": target.Name}}
}
