package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

// TestConcurrentWritesAreSerialised is the regression for the log storm:
// 318 "ai: event extend failed: database is locked" in one day. Writers used to
// race for the single SQLite write lock and lose immediately.
func TestConcurrentWritesAreSerialised(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "kanjia.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()

	const writers, each = 8, 40
	var wg sync.WaitGroup
	errs := make(chan error, writers*each)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < each; j++ {
				_, err := st.InsertEvent(context.Background(), Event{
					LensID:    "cam1#1",
					Type:      "motion",
					Level:     1,
					StartMS:   int64(i*each + j),
					EndMS:     int64(i*each+j) + 1000,
					Score:     0.5,
					ThumbPath: "x.jpg",
					CreatedAt: int64(i*each + j),
				})
				if err != nil {
					errs <- err
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("write failed: %v", err)
	}
	n, err := st.EventUsage(context.Background())
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if n.Count != writers*each {
		t.Fatalf("events = %d, want %d", n.Count, writers*each)
	}
}

// TestMixedReadsWritesAndAuditStayClean is the regression for
// SQLITE_BUSY_SNAPSHOT (517): pooled connections that read and then write, or
// an ungated audit INSERT landing inside another connection's statement, fail
// with a busy error the busy handler never retries. Reads, event inserts and
// audit rows now run concurrently without a single failure.
func TestMixedReadsWritesAndAuditStayClean(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "kanjia.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	ctx := context.Background()

	const workers, rounds = 6, 30
	var wg sync.WaitGroup
	errs := make(chan error, workers*rounds*3)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				if _, err := st.InsertEvent(ctx, Event{
					LensID: "cam1#1", Type: "motion", Level: 1,
					StartMS: int64(w*rounds+i) * 1000, EndMS: int64(w*rounds+i)*1000 + 900,
					Score: 0.4, ThumbPath: "x.jpg", CreatedAt: int64(w*rounds + i),
				}); err != nil {
					errs <- err
				}
				if _, err := st.ListEvents(ctx, EventFilter{LensID: "cam1#1", Limit: 20}); err != nil {
					errs <- err
				}
				if err := st.Audit(ctx, "tester", "test.round", "detail", "127.0.0.1"); err != nil {
					errs <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if errors.Is(err, ErrBusy) {
			t.Fatalf("write went busy under mixed load: %v", err)
		}
		t.Fatalf("mixed load failed: %v", err)
	}
}

// TestWritesAfterCloseReturnErrClosing keeps shutdown honest: background
// writers must see a typed error, not the driver's "sql: database is closed".
func TestWritesAfterCloseReturnErrClosing(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "kanjia.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if !st.Closing() {
		t.Fatal("Closing() = false after Close")
	}
	_, err = st.InsertEvent(context.Background(), Event{LensID: "cam1#1", Type: "motion"})
	if !errors.Is(err, ErrClosing) {
		t.Fatalf("err = %v, want ErrClosing", err)
	}
	if err := st.SetSetting(context.Background(), "k", "v"); !errors.Is(err, ErrClosing) {
		t.Fatalf("setting err = %v, want ErrClosing", err)
	}
}

// TestWriteTxCommitsAndRollsBack covers the transaction path used by person
// deletion and event-face replacement.
func TestWriteTxCommitsAndRollsBack(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "kanjia.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	ctx := context.Background()

	err = st.writeTx(ctx, "test commit", func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO settings(key, value, updated_at) VALUES (?,?,?)`, "a", "1", 1)
		return err
	})
	if err != nil {
		t.Fatalf("commit tx: %v", err)
	}
	if v, ok, _ := st.Setting(ctx, "a"); !ok || v != "1" {
		t.Fatalf("setting a = %q/%v, want 1/true", v, ok)
	}

	boom := errors.New("boom")
	err = st.writeTx(ctx, "test rollback", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key, value, updated_at) VALUES (?,?,?)`, "b", "2", 2); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("rollback err = %v, want boom", err)
	}
	if _, ok, _ := st.Setting(ctx, "b"); ok {
		t.Fatal("setting b survived a rolled-back transaction")
	}
}
