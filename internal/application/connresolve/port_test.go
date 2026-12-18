// Package connresolve verifies PostgreSQL omitted-port defaulting.
package connresolve

import "testing"

func TestApplyPostgreSQLDefaultPort(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		dialect  string
		port     int
		explicit bool
		want     int
	}{
		{name: "postgresql omitted", dialect: "postgresql", port: 3306, want: 5432},
		{name: "postgresql explicit", dialect: "postgresql", port: 3306, explicit: true, want: 3306},
		{name: "mysql omitted", dialect: "mysql", port: 3306, want: 3306},
		{name: "auto-detect omitted", dialect: "", port: 3306, want: 3306},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := ApplyPostgreSQLDefaultPort(tt.dialect, tt.port, tt.explicit)
			if got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestApplyDialectDefaultPort(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		dialect  string
		port     int
		explicit bool
		want     int
	}{
		{name: "postgresql omitted", dialect: "postgresql", port: 3306, want: 5432},
		{name: "postgresql explicit", dialect: "postgresql", port: 3306, explicit: true, want: 3306},
		{name: "clickhouse omitted", dialect: "clickhouse", port: 3306, want: 9000},
		{name: "clickhouse explicit", dialect: "clickhouse", port: 19000, explicit: true, want: 19000},
		{name: "mysql omitted", dialect: "mysql", port: 3306, want: 3306},
		{name: "auto-detect omitted", dialect: "", port: 3306, want: 3306},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := ApplyDialectDefaultPort(tt.dialect, tt.port, tt.explicit)
			if got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}
