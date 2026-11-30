package postgresqlmeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func (p *Provider) resolveIndexOpclass(ctx context.Context, req spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
	target := spec.PGIndexOpclassTarget{
		Table:  spec.PGDestructiveTableTarget{Table: spec.Table{Schema: req.Schema, Name: req.Name}},
		Column: req.Qualifiers["column"], Method: req.Qualifiers["method"],
		Schema: req.Qualifiers["opclass_schema"], Name: req.Qualifiers["opclass"],
	}
	if !target.Qualified() {
		return nil, nil
	}
	state := spec.PGIndexOpclassState{Target: target}
	err := p.db.QueryRowContext(ctx, `
		select exists (select 1 from pg_catalog.pg_opclass o
			where o.opcmethod OPERATOR(pg_catalog.=) m.oid
			  and o.opcnamespace OPERATOR(pg_catalog.=) ns.oid
			  and o.opcname OPERATOR(pg_catalog.=) $6::pg_catalog.text)
		from pg_catalog.pg_namespace n
		join pg_catalog.pg_class c on c.relnamespace OPERATOR(pg_catalog.=) n.oid
		join pg_catalog.pg_attribute a on a.attrelid OPERATOR(pg_catalog.=) c.oid
		join pg_catalog.pg_am m on m.amname OPERATOR(pg_catalog.=) $4::pg_catalog.text and m.amtype OPERATOR(pg_catalog.=) 'i'
		join pg_catalog.pg_namespace ns on ns.nspname OPERATOR(pg_catalog.=) $5::pg_catalog.text
		where n.nspname OPERATOR(pg_catalog.=) $1::pg_catalog.text
		  and c.relname OPERATOR(pg_catalog.=) $2::pg_catalog.text
		  and c.relkind OPERATOR(pg_catalog.=) 'r' and c.relpersistence OPERATOR(pg_catalog.=) 'p' and not c.relispartition
		  and a.attname OPERATOR(pg_catalog.=) $3::pg_catalog.text and a.attnum OPERATOR(pg_catalog.>) 0 and not a.attisdropped
	`, req.Schema, req.Name, target.Column, target.Method, target.Schema, target.Name).Scan(&state.Exists)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read PostgreSQL index operator class membership: %w", err)
	}
	return &spec.ObjectSnapshot{PGIndexOpclass: &state}, nil
}
