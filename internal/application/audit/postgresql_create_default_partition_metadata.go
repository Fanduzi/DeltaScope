package audit

import (
	"context"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func enrichPGCreateDefaultPartitions(ctx context.Context, request *MetadataRequest, statements []spec.Statement) error {
	for _, s := range statements {
		lookup := spec.PGCreateDefaultPartitionLookup(s)
		if lookup == nil || s.Metadata == nil || !spec.PG17Observed(s.Metadata.Instance) {
			continue
		}
		snapshot, err := resolveObjectSnapshot(ctx, request, spec.DialectPostgreSQL, lookup)
		if err != nil {
			return err
		}
		if snapshot == nil || snapshot.PGCreateDefaultPartition == nil {
			continue
		}
		state, decl := *snapshot.PGCreateDefaultPartition, s.DDL.PGCreateDefaultPartition
		if state.Target == decl.Target && state.Parent == decl.Parent {
			s.Metadata.PGCreateDefaultPartition = &state
		}
	}
	return nil
}
