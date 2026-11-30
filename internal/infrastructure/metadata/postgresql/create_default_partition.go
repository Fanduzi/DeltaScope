package postgresqlmeta

import (
	"context"
	"fmt"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func (p *Provider) resolveCreateDefaultPartition(ctx context.Context, req spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
	target := spec.PGDestructiveTableTarget{Table: spec.Table{Schema: req.Schema, Name: req.Name}}
	if !target.Qualified() || len(req.PGDestructiveTargets) != 1 || !req.PGDestructiveTargets[0].Qualified() {
		return nil, nil
	}
	state := spec.PGCreateDefaultPartitionState{Target: target, Parent: req.PGDestructiveTargets[0]}
	err := p.db.QueryRowContext(ctx, `select dn.oid is not null, dst.oid is not null,
       coalesce(parent.relkind::pg_catalog.text, ''),
       coalesce(parent.relpersistence::pg_catalog.text, ''),
       coalesce(pt.partstrat::pg_catalog.text, ''),
       case when pt.partdefid OPERATOR(pg_catalog.=) 0::pg_catalog.oid then 'free'
            when child.oid is not null and not edge.inhdetachpending then 'occupied'
            else '' end
from (values (1)) as witness(dummy)
left join pg_catalog.pg_namespace dn on dn.nspname OPERATOR(pg_catalog.=) $1::pg_catalog.text
left join pg_catalog.pg_class dst on dst.relnamespace OPERATOR(pg_catalog.=) dn.oid
    and dst.relname OPERATOR(pg_catalog.=) $2::pg_catalog.text
left join pg_catalog.pg_namespace pn on pn.nspname OPERATOR(pg_catalog.=) $3::pg_catalog.text
left join pg_catalog.pg_class parent on parent.relnamespace OPERATOR(pg_catalog.=) pn.oid
    and parent.relname OPERATOR(pg_catalog.=) $4::pg_catalog.text
left join pg_catalog.pg_partitioned_table pt on pt.partrelid OPERATOR(pg_catalog.=) parent.oid
left join pg_catalog.pg_class child on child.oid OPERATOR(pg_catalog.=) pt.partdefid and child.relispartition
left join pg_catalog.pg_inherits edge on edge.inhparent OPERATOR(pg_catalog.=) parent.oid
    and edge.inhrelid OPERATOR(pg_catalog.=) child.oid`, req.Schema, req.Name, state.Parent.Table.Schema, state.Parent.Table.Name).Scan(
		&state.SchemaExists, &state.TargetExists, &state.ParentKind, &state.ParentPersistence, &state.Strategy, &state.DefaultSlot,
	)
	if err != nil {
		return nil, fmt.Errorf("read PostgreSQL default partition premises: %w", err)
	}
	return &spec.ObjectSnapshot{PGCreateDefaultPartition: &state}, nil
}
