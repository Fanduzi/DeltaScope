package audit

import (
	"context"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func enrichPGIndexOpclasses(ctx context.Context, request *MetadataRequest, statements []spec.Statement) error {
	for _, s := range statements {
		lookup := spec.PGIndexOpclassLookup(s)
		if lookup == nil || s.Metadata == nil || !spec.PG17Observed(s.Metadata.Instance) {
			continue
		}
		object, err := resolveObjectSnapshot(ctx, request, spec.DialectPostgreSQL, lookup)
		if err != nil {
			return err
		}
		if object != nil && object.PGIndexOpclass != nil && object.PGIndexOpclass.Target == *s.DDL.PGIndexOpclass {
			state := *object.PGIndexOpclass
			s.Metadata.PGIndexOpclass = &state
		}
	}
	return nil
}
