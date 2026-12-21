package main

import (
	"database/sql"
	"errors"

	_ "modernc.org/sqlite"
)

// migrateDb adds the columns used for tracking the slack message of a session
// (older databases don't have them).
func migrateDb(db *sql.DB) error {
	cols := map[string]string{
		"channel_id": "TEXT NOT NULL DEFAULT ''",
		"message_ts": "TEXT NOT NULL DEFAULT ''",
		"posted_at":  "INTEGER NOT NULL DEFAULT 0",
		"end_time":   "TEXT NOT NULL DEFAULT ''",
	}
	rows, err := db.Query(`PRAGMA table_info(sleep_logs_sent)`)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		have[name] = true
	}
	rows.Close()
	for name, def := range cols {
		if have[name] {
			continue
		}
		if _, err := db.Exec("ALTER TABLE sleep_logs_sent ADD COLUMN " + name + " " + def); err != nil {
			return err
		}
	}
	return nil
}

// GetRecord returns the stored record for a data point, or nil if none.
func (b *Bot) GetRecord(name string) (*DbSleepRecord, error) {
	var r DbSleepRecord
	err := b.Db.QueryRow(`
		SELECT data_point_name, date, efficiency, duration, channel_id, message_ts, posted_at, end_time
		FROM sleep_logs_sent WHERE data_point_name = ?;`, name).
		Scan(&r.DataPointName, &r.Date, &r.Efficiency, &r.Duration, &r.ChannelID, &r.MessageTS, &r.PostedAt, &r.EndTime)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (b *Bot) SaveMinimalSleepLog(record DbSleepRecord) error {

	// insert the record into the database
	_, err := b.Db.Exec(`
		INSERT OR REPLACE INTO sleep_logs_sent
			(data_point_name, date, efficiency, duration, channel_id, message_ts, posted_at, end_time)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?);
	`, record.DataPointName, record.Date, record.Efficiency, record.Duration,
		record.ChannelID, record.MessageTS, record.PostedAt, record.EndTime)
	if err != nil {
		return err
	}

	return nil
}

func (b *Bot) HasRecordAlreadyBeenSent(recordName string) (bool, error) {

	res, err := b.Db.Query(`
		SELECT COUNT(*) FROM sleep_logs_sent WHERE data_point_name = ?;
	`, recordName)
	if err != nil {
		return false, err
	}
	defer res.Close()

	var count int
	if res.Next() {
		err = res.Scan(&count)
		if err != nil {
			return false, err
		}
	}

	return count > 0, nil
}

func (b *Bot) GetRecordsAfter(date string, excludeName string) ([]DbSleepRecord, error) {
	var records []DbSleepRecord
	res, err := b.Db.Query(`
		SELECT data_point_name, date, efficiency, duration FROM sleep_logs_sent WHERE date > ? AND data_point_name != ?;
	`, date, excludeName)
	if err != nil {
		return records, err
	}
	defer res.Close()

	for res.Next() {
		var record DbSleepRecord
		err = res.Scan(&record.DataPointName, &record.Date, &record.Efficiency, &record.Duration)
		if err != nil {
			return records, err
		}
		records = append(records, record)
	}

	return records, nil
}
