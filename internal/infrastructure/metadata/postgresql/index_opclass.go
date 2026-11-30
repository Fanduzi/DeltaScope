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
		HasParameters: req.Qualifiers["has_parameters"] == "true", IndexName: req.Qualifiers["index_name"], IfNotExists: req.Qualifiers["if_not_exists"] == "true",
	}
	if !target.Qualified() {
		return nil, nil
	}
	state := spec.PGIndexOpclassState{Target: target}
	err := p.db.QueryRowContext(ctx, `
	select o.oid is not null,
	       case when src.typisdefined and input.typisdefined
	                 and src.typtype OPERATOR(pg_catalog.=) 'b' and input.typtype OPERATOR(pg_catalog.=) 'b'
	                 and src.typelem OPERATOR(pg_catalog.=) 0::pg_catalog.oid
	                 and input.typelem OPERATOR(pg_catalog.=) 0::pg_catalog.oid
	            then case when src.oid OPERATOR(pg_catalog.=) input.oid or exists (
	                 select 1 from pg_catalog.pg_cast x
	                 where x.castsource OPERATOR(pg_catalog.=) src.oid
	                   and x.casttarget OPERATOR(pg_catalog.=) input.oid
	                   and x.castmethod OPERATOR(pg_catalog.=) 'b'
	                   and x.castcontext OPERATOR(pg_catalog.=) 'i'
	            ) then 'compatible' else 'incompatible' end
	            else '' end,
	       case when not $7::pg_catalog.bool or $8::pg_catalog.text OPERATOR(pg_catalog.=) '' then ''
	            when exists (select 1 from pg_catalog.pg_class dst
	                          where dst.relnamespace OPERATOR(pg_catalog.=) n.oid
	                            and dst.relname OPERATOR(pg_catalog.=) $8::pg_catalog.text) then 'occupied'
	            else 'vacant' end,
	       -- The PostgreSQL 17 built-in B-tree and BRIN handlers both use options slot 5.
	       case when $7::pg_catalog.bool and o.oid is not null and (
	                (m.amname OPERATOR(pg_catalog.=) 'btree' and m.amhandler OPERATOR(pg_catalog.=) 'pg_catalog.bthandler'::pg_catalog.regproc) or
	                (m.amname OPERATOR(pg_catalog.=) 'brin' and m.amhandler OPERATOR(pg_catalog.=) 'pg_catalog.brinhandler'::pg_catalog.regproc))
	            then case when exists (
	                 select 1 from pg_catalog.pg_amproc p
	                 where p.amprocfamily OPERATOR(pg_catalog.=) o.opcfamily
	                   and p.amproclefttype OPERATOR(pg_catalog.=) o.opcintype
	                   and p.amprocrighttype OPERATOR(pg_catalog.=) o.opcintype
	                   and p.amprocnum OPERATOR(pg_catalog.=) 5::pg_catalog.int2
	            ) then 'present' else 'absent' end
	            else '' end
	from pg_catalog.pg_namespace n
	join pg_catalog.pg_class c on c.relnamespace OPERATOR(pg_catalog.=) n.oid
	join pg_catalog.pg_attribute a on a.attrelid OPERATOR(pg_catalog.=) c.oid
	join pg_catalog.pg_am m on m.amname OPERATOR(pg_catalog.=) $4::pg_catalog.text and m.amtype OPERATOR(pg_catalog.=) 'i'
	join pg_catalog.pg_namespace ns on ns.nspname OPERATOR(pg_catalog.=) $5::pg_catalog.text
	left join pg_catalog.pg_opclass o on o.opcmethod OPERATOR(pg_catalog.=) m.oid
	    and o.opcnamespace OPERATOR(pg_catalog.=) ns.oid and o.opcname OPERATOR(pg_catalog.=) $6::pg_catalog.text
	left join pg_catalog.pg_type src on src.oid OPERATOR(pg_catalog.=) a.atttypid
	left join pg_catalog.pg_type input on input.oid OPERATOR(pg_catalog.=) o.opcintype
	where n.nspname OPERATOR(pg_catalog.=) $1::pg_catalog.text
	  and c.relname OPERATOR(pg_catalog.=) $2::pg_catalog.text
	  and c.relkind OPERATOR(pg_catalog.=) 'r' and c.relpersistence OPERATOR(pg_catalog.=) 'p' and not c.relispartition
	  and a.attname OPERATOR(pg_catalog.=) $3::pg_catalog.text and a.attnum OPERATOR(pg_catalog.>) 0 and not a.attisdropped
	`, req.Schema, req.Name, target.Column, target.Method, target.Schema, target.Name, target.HasParameters, target.IndexName).Scan(&state.Exists, &state.InputCompatibility, &state.DestinationStatus, &state.ParameterSupport)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read PostgreSQL index operator class premises: %w", err)
	}
	return &spec.ObjectSnapshot{PGIndexOpclass: &state}, nil
}
