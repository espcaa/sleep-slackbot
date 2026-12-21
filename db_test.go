package main

import (
	"database/sql"
	"testing"
	"time"
)

func TestMigrateAndRoundtrip(t *testing.T) {
	db, err := sql.Open("sqlite", t.TempDir()+"/t.db")
	if err != nil {
		t.Fatal(err)
	}
	// old schema
	if _, err := db.Exec(`CREATE TABLE sleep_logs_sent (data_point_name TEXT PRIMARY KEY, date TEXT, efficiency INTEGER, duration INTEGER);
		INSERT INTO sleep_logs_sent VALUES ('old','2026-12-01',90,400);`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // idempotent
		if err := migrateDb(db); err != nil {
			t.Fatal(err)
		}
	}
	b := &Bot{Db: db}
	old, err := b.GetRecord("old")
	if err != nil || old == nil || old.MessageTS != "" {
		t.Fatalf("old row: %+v %v", old, err)
	}
	want := DbSleepRecord{"n", "2026-12-08", 80, 500, "C1", "123.456", 1000, "2026-12-08T07:00:00Z"}
	if err := b.SaveMinimalSleepLog(want); err != nil {
		t.Fatal(err)
	}
	got, _ := b.GetRecord("n")
	if got == nil || *got != want {
		t.Fatalf("got %+v", got)
	}
	if r, _ := b.GetRecord("missing"); r != nil {
		t.Fatal("expected nil")
	}
	hist, _ := b.GetRecordsAfter("2026-01-01", "n")
	if len(hist) != 1 || hist[0].DataPointName != "old" {
		t.Fatalf("history: %+v", hist)
	}
}

func TestIsSettled(t *testing.T) {
	now := time.Now()
	if IsSettled(now.Add(-10*time.Minute), now) {
		t.Fatal("10 minutes after the end should not be settled")
	}
	if !IsSettled(now.Add(-2*time.Hour), now) {
		t.Fatal("2 hours after the end should be settled")
	}
}
