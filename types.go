package main

type Config struct {
	GoogleClientID           string
	GoogleClientSecret       string
	GoogleHealthRefreshToken string
}

type DbSleepRecord struct {
	DataPointName string `db:"data_point_name"` // primary key
	Date          string `db:"date"`            // "2026-07-09"
	Efficiency    int    `db:"efficiency"`
	Duration      int    `db:"duration"`
	ChannelID     string `db:"channel_id"` // slack message that holds the roast
	MessageTS     string `db:"message_ts"`
	PostedAt      int64  `db:"posted_at"` // unix seconds, first post
	EndTime       string `db:"end_time"`  // RFC3339, session end when last posted/updated
}
