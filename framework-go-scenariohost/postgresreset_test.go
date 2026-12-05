package scenariohost

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

// Every scenario starts from an empty database: the same dirtying write (a constructor's CREATE TABLE IF
// NOT EXISTS and a plain INSERT) succeeds in each, no row one wrote reaches the next,
// and the database is gone with the scenario.
func TestRunScenario_GivesEveryScenarioItsOwnDatabase(t *testing.T) {
	h := Start(t)
	if h.PostgresURL == "" {
		t.Skip("postgres is not booted under -short")
	}
	const dirtySQL = "create table if not exists scenario_rows (id text primary key); insert into scenario_rows values ('dirtied')"
	before := h.PostgresDSN()
	var dsns []string
	scenario := func(t *testing.T) {
		dsn := h.PostgresDSN()
		dsns = append(dsns, dsn)
		if dsn == h.PostgresURL {
			t.Errorf("PostgresDSN = the host's own database, want one of the scenario's own")
		}

		ctx := t.Context()
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		defer func() { _ = conn.Close(context.Background()) }()
		if _, err := conn.Exec(ctx, dirtySQL); err != nil {
			t.Fatalf("dirty the database: %v", err)
		}
		var n int
		if err := conn.QueryRow(ctx, "select count(*) from scenario_rows").Scan(&n); err != nil || n != 1 {
			t.Fatalf("rows after the dirtying write = %d, %v; want only the one this scenario wrote", n, err)
		}
		if _, err := conn.Exec(ctx, "insert into scenario_rows values ('written')"); err != nil {
			t.Fatalf("write a row: %v", err)
		}
	}
	h.RunScenario(t, probeComponent, "db-first-P1", scenario)
	h.RunScenario(t, probeComponent, "db-second-P1", scenario)

	if got := h.PostgresDSN(); got != before {
		t.Errorf("PostgresDSN after the scenarios = %q, want the previous answer %q", got, before)
	}
	if len(dsns) != 2 || dsns[0] == dsns[1] {
		t.Fatalf("scenario DSNs = %q, want two distinct databases", dsns)
	}
	for _, dsn := range dsns {
		if dsn != h.PostgresURL && databaseExists(t, h, databaseOf(t, dsn)) {
			t.Errorf("database %q outlived its scenario", databaseOf(t, dsn))
		}
	}
}

// A host without Postgres (-short) still runs its scenarios: no database is asked for, so none
// that uses no Postgres is skipped.
func TestRunScenario_WithoutPostgresRunsTheScenario(t *testing.T) {
	h := newHost()
	h.ResultsRoot = t.TempDir()
	ran := false
	h.RunScenario(t, probeComponent, "no-postgres-P1", func(t *testing.T) {
		ran = true
		if got := h.PostgresDSN(); got != "" {
			t.Errorf("PostgresDSN = %q, want none", got)
		}
	})
	if !ran || len(h.LaunchDatabases()) != 0 {
		t.Errorf("ran = %v, databases = %v; want the scenario run and no database", ran, h.LaunchDatabases())
	}
}
