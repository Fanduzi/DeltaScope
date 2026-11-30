package spec

import "strconv"

// PGIndexOpclassTarget binds one CREATE INDEX column key to an explicitly qualified operator class.
type PGIndexOpclassTarget struct {
	Table              PGDestructiveTableTarget
	Column, Method     string
	Schema, Name       string
	HasUnprovenClauses bool
	HasParameters      bool
	IndexName          string
	IfNotExists        bool
}

// Qualified reports whether both identities are independent of session namespace selection.
func (t PGIndexOpclassTarget) Qualified() bool {
	return t.Table.Qualified() && (PGDestructiveTableTarget{Table: Table{Schema: t.Schema, Name: t.Name}}).Qualified() && t.Column != "" && t.Method != ""
}

// PGIndexOpclassState binds the catalog premises to one exact declaration.
type PGIndexOpclassState struct {
	Target             PGIndexOpclassTarget
	Exists             bool
	InputCompatibility string // compatible, incompatible, or empty when unproved
	DestinationStatus  string // vacant, occupied, or empty when unproved
	ParameterSupport   string // present, absent, or empty when unproved
}

// PGIndexOpclassLookup requests one bound target, key, access method and operator class.
func PGIndexOpclassLookup(s Statement) *ObjectLookupRequest {
	if s.Dialect != DialectPostgreSQL || s.Kind != KindDDL || s.Unsupported != nil || s.DDL == nil ||
		s.DDL.Operation != DDLOperationCreateIndex || s.DDL.PGIndexOpclass == nil {
		return nil
	}
	target := s.DDL.PGIndexOpclass
	if !target.Qualified() || target.HasUnprovenClauses {
		return nil
	}
	return &ObjectLookupRequest{Type: "pg_index_opclass", Schema: target.Table.Table.Schema, Name: target.Table.Table.Name,
		Qualifiers: map[string]string{"column": target.Column, "method": target.Method, "opclass_schema": target.Schema, "opclass": target.Name,
			"has_parameters": strconv.FormatBool(target.HasParameters), "index_name": target.IndexName, "if_not_exists": strconv.FormatBool(target.IfNotExists)}}
}
