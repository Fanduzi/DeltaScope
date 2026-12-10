package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestDelimiterOnlyInClientFraming(t *testing.T) {
	for _, quote := range []string{"'", "\"", "`"} {
		first := "SELECT " + quote + "x\nDELIMITER //\ny" + quote + ";"
		chunks := splitSQLStatements(first+" DELETE FROM users;", spec.DialectMySQL)
		if len(chunks) != 2 || chunks[0].SQL != first || chunks[1].SQL != "DELETE FROM users;" || chunks[1].Line != 3 {
			t.Fatalf("unexpected chunks: %+v", chunks)
		}
	}
	const comment = "/*\nDELIMITER //\n*/\nDELETE FROM users;"
	chunks := splitSQLStatements(comment, spec.DialectMySQL)
	if len(chunks) != 1 || chunks[0].SQL != comment {
		t.Fatalf("comment changed: %+v", chunks)
	}
	r, err := AuditSQL(context.Background(), Request{SQL: comment, Dialect: spec.DialectMySQL})
	if err != nil || len(r.Statements) != 1 || len(t05FindingsByRule(r, 0, "dml.where.require")) != 1 {
		t.Fatalf("comment-framed DELETE not audited: %v", err)
	}
	const routine = "CREATE PROCEDURE p() BEGIN SELECT 1; END"
	chunks = splitSQLStatements("  delimiter //\r\n"+routine+"//\nDELIMITER ;\n  DELETE FROM users;", spec.DialectMySQL)
	if len(chunks) != 2 || chunks[0].SQL != routine || chunks[0].Line != 2 || chunks[1].Line != 4 || chunks[1].Column != 3 {
		t.Fatalf("client framing: %+v", chunks)
	}
	const pg = "SELECT $tag$x\nDELIMITER //\ny$tag$;"
	chunks = splitSQLStatements(pg+" /* outer /* inner */\nDELIMITER //\n*/ DELETE FROM users;", spec.DialectPostgreSQL)
	if len(chunks) != 2 || chunks[0].SQL != pg || !strings.Contains(chunks[1].SQL, "DELIMITER //") {
		t.Fatalf("PG literal/comment changed: %+v", chunks)
	}
}

func TestStatementPositionsAcrossLargeSemicolonBatch(t *testing.T) {
	const n = 100000
	chunks := splitSQLStatements(strings.Repeat(";", n)+"\n  DELETE FROM users;", spec.DialectMySQL)
	if len(chunks) != n+1 || chunks[n-1].Line != 1 || chunks[n-1].Column != n || chunks[n].Line != 2 || chunks[n].Column != 3 || chunks[n].SQL != "DELETE FROM users;" {
		t.Fatal("incorrect positions after long batch")
	}
}
