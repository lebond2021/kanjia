package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The queue has to stay usable on a database that has been recording for months.
// This test builds that database synthetically and measures the operations the
// worker performs, plus the query plans behind them, so a regression that turns
// "claim one row" into "scan the table" shows up as a number instead of a
// complaint from a NAS.
//
// It is skipped in -short mode: 100k events is a measurement, not a unit test.
func TestQueueScale(t *testing.T) {
	if testing.Short() {
		t.Skip("scale measurement")
	}
	for _, n := range []int{1_000, 10_000, 100_000} {
		t.Run(fmt.Sprintf("%d_events", n), func(t *testing.T) {
			s := openTemp(t)
			ctx := context.Background()
			const now = int64(1_700_000_000_000)

			start := time.Now()
			seedEvents(t, s, n, now)
			t.Logf("seed %d events: %v", n, time.Since(start).Round(time.Millisecond))

			start = time.Now()
			enq, err := s.EnqueueFaceScanTasks(ctx, now-30*24*3600*1000, "model-a", now)
			if err != nil {
				t.Fatalf("enqueue: %v", err)
			}
			t.Logf("enqueue %d rows: %v (inserted=%d)", n, time.Since(start).Round(time.Millisecond), enq.Inserted)

			// Claim and finish a sample the way the worker does: one row at a time.
			const sample = 200
			start = time.Now()
			for i := 0; i < sample; i++ {
				task, ok, err := s.ClaimFaceScanTask(ctx, now, "scale")
				if err != nil || !ok {
					t.Fatalf("claim %d: ok=%v err=%v", i, ok, err)
				}
				if err := s.FinishFaceScanTask(ctx, FaceScanOutcome{
					EventID: task.EventID, ClaimToken: task.ClaimToken, Frames: 1, AtMS: now,
				}); err != nil {
					t.Fatalf("finish %d: %v", i, err)
				}
			}
			t.Logf("claim+finish %d rows: %v (%.2f ms/row)",
				sample, time.Since(start).Round(time.Millisecond), float64(time.Since(start).Microseconds())/1000/sample)

			start = time.Now()
			q, err := s.FaceScanQueue(ctx, now)
			if err != nil {
				t.Fatalf("queue: %v", err)
			}
			t.Logf("queue stats: %v (pending=%d done=%d)", time.Since(start).Round(time.Microsecond), q.Pending, q.Done)

			start = time.Now()
			next, ok, err := s.NextFaceScanDueMS(ctx)
			if err != nil || !ok {
				t.Fatalf("next due: ok=%v err=%v", ok, err)
			}
			t.Logf("next due (%d): %v", next, time.Since(start).Round(time.Microsecond))

			// EXPLAIN cannot take bound parameters, so both placeholders are
			// filled with the values the test uses.
			claimPlanSQL := strings.Replace(claimReadySQL, "?", "'"+FaceScanPending+"'", 1)
			claimPlanSQL = strings.Replace(claimPlanSQL, "?", fmt.Sprint(now), 1)
			for _, q := range []struct{ name, sql string }{
				{"claim", claimPlanSQL},
				{"next_due", `SELECT MIN(next_try_ms) FROM face_scan_tasks WHERE state = '` + FaceScanPending + `'`},
				{"stats", `SELECT state, COUNT(*) FROM face_scan_tasks GROUP BY state`},
			} {
				plan := explain(t, s, q.sql)
				t.Logf("plan %s:\n%s", q.name, plan)
				// The queue is only cheap while these two queries are index
				// lookups. A temp B-tree here means "sort every pending row on
				// every claim", which is how a NAS ends up with a stalled worker.
				if q.name == "claim" || q.name == "next_due" {
					if !strings.Contains(plan, "idx_face_scan_tasks_state_due") {
						t.Errorf("plan %s does not use idx_face_scan_tasks_state_due:\n%s", q.name, plan)
					}
					if strings.Contains(plan, "TEMP B-TREE") {
						t.Errorf("plan %s sorts with a temp B-tree:\n%s", q.name, plan)
					}
				}
			}
		})
	}
}

// seedEvents writes n person events straight into the table. InsertEvent would
// run one transaction per row, which measures the transaction, not the queue.
func seedEvents(t *testing.T, s *Store, n int, now int64) {
	t.Helper()
	ctx := context.Background()
	err := s.writeTx(ctx, "seed events", func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx,
			`INSERT INTO events(lens_id, type, level, start_ms, end_ms, score, has_person, created_at)
			 VALUES(?, 'person', 1, ?, ?, 0.9, 1, ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i := 0; i < n; i++ {
			// One event per minute going back from now: the window logic sees a
			// realistic spread instead of n events at the same instant.
			start := now - int64(n-i)*60_000
			if _, err := stmt.ExecContext(ctx, "cam#1", start, start+30_000, start); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
}

// explain returns the query plan as one line per row, so a full table scan is
// visible in the test log.
func explain(t *testing.T, s *Store, query string) string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query)
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	defer rows.Close()
	out := ""
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("scan plan: %v", err)
		}
		out += "  " + detail + "\n"
	}
	return out
}
