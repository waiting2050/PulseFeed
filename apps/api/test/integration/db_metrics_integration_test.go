//go:build integration

package integration

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	metrics "pulsefeed/internal/infra/metrics"
)

func TestDatabaseWaitMetrics(t *testing.T) {
	db, err := sql.Open("mysql", envOr("PULSEFEED_IT_MYSQL_DSN", defaultMySQLDSN))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	held, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	before := db.Stats()
	wait, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()
	if conn, e := db.Conn(wait); !errors.Is(e, context.DeadlineExceeded) {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("expected pool timeout, got %v", e)
	}
	after := db.Stats()
	if after.WaitCount <= before.WaitCount || after.WaitDuration <= before.WaitDuration {
		t.Fatal("did not observe pool pressure")
	}
	for _, component := range []string{"api", "worker"} {
		m := metrics.New(component)
		m.RegisterDB(db)
		families, e := m.Registry().Gather()
		if e != nil {
			t.Fatal(e)
		}
		expected := map[string]float64{"go_sql_wait_count_total": float64(after.WaitCount), "go_sql_wait_duration_seconds_total": after.WaitDuration.Seconds(), "go_sql_in_use_connections": 1, "go_sql_max_open_connections": 1}
		for _, family := range families {
			name := family.GetName()
			if want, ok := expected[name]; ok {
				metric := family.Metric[0]
				if got := metric.GetCounter().GetValue() + metric.GetGauge().GetValue(); got != want {
					t.Fatalf("%s %s=%v want %v", component, name, got, want)
				}
				delete(expected, name)
			}
		}
		if len(expected) != 0 {
			t.Fatalf("missing metrics %v", expected)
		}
	}
}
