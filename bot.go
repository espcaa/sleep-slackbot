package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"time"

	_ "modernc.org/sqlite"

	googlehealthgo "github.com/espcaa/google-health-go"
	"github.com/robfig/cron/v3"
	"github.com/slack-go/slack"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// UpdateWindow is how long after the first post a session is re-checked for
// changes (e.g. waking up briefly and going back to sleep).
const UpdateWindow = 8 * time.Hour

// SettleDelay is how long a session must have been over before the first post,
// so a short wake-up in the night doesn't get roasted as if it were the end.
const SettleDelay = 90 * time.Minute

// IsSettled reports whether a session ended long enough ago to be posted.
func IsSettled(end, now time.Time) bool {
	return now.Sub(end) >= SettleDelay
}

type Bot struct {
	Config        Config
	Db            *sql.DB
	GHealthClient *googlehealthgo.Client
	AiClient      *AiClient
	SlackClient   *slack.Client
}

func NewBot(config Config) (*Bot, error) {

	db, err := sql.Open("sqlite", "./data.db")
	if err != nil {
		return nil, err
	}

	// create the table with the data point names + simplified sleep log data
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS sleep_logs_sent (
			data_point_name TEXT PRIMARY KEY,
			date TEXT,
			efficiency INTEGER,
			duration INTEGER
		);`)
	if err != nil {
		return nil, err
	}

	if err := migrateDb(db); err != nil {
		return nil, err
	}

	return &Bot{
		Config:        config,
		Db:            db,
		GHealthClient: nil,
		AiClient:      nil,
		SlackClient:   nil,
	}, nil
}

func (b *Bot) Start() {
	log.Println("sleepbot started!")

	// authenticate with ghealth api

	httpClient := GetAuthenticatedHttpClient(b.Config)
	gHealthClient := googlehealthgo.NewClient(httpClient)
	b.GHealthClient = gHealthClient

	// get env files for the ai client
	var aiApiKey string
	var aiModel string
	var aiBaseUrl string

	aiApiKey = os.Getenv("AI_API_KEY")
	aiModel = os.Getenv("AI_MODEL")
	aiBaseUrl = os.Getenv("AI_BASE_URL")

	b.AiClient = NewAiClient(aiBaseUrl, aiApiKey, aiModel)

	// slack client

	slackToken := os.Getenv("SLACK_BOT_TOKEN")
	b.SlackClient = slack.New(slackToken)

	// start the loop
	c := cron.New()

	// start a first tick
	b.Tick()

	c.AddFunc("*/10 * * * *", func() {
		b.Tick()
	})

	c.AddFunc("0 0 1 * *", func() {
		// clear any item with a date older than 30 days
		_, err := b.Db.Exec("DELETE FROM sleep_logs_sent WHERE date < date('now', '-30 days')")
		if err != nil {
			log.Printf("failed to clear old sleep logs: %v", err)
		}
	})

	c.Run()
	defer c.Stop()
}

func GetAuthenticatedHttpClient(config Config) *http.Client {
	ctx := context.Background()

	oauthConfig := &oauth2.Config{
		ClientID:     config.GoogleClientID,
		ClientSecret: config.GoogleClientSecret,
		Endpoint:     google.Endpoint,
	}

	token := &oauth2.Token{
		RefreshToken: config.GoogleHealthRefreshToken,
	}

	httpClient := oauthConfig.Client(ctx, token)

	return httpClient
}

func (b *Bot) Tick() {
	// get the sleep info of the last 24 hours
	log.Println("tick!")

	res, err := b.GHealthClient.Reconcile(googlehealthgo.DataTypeSleep, googlehealthgo.QueryOptions{
		StartTime: time.Now().Add(-48 * time.Hour).UTC(),
		EndTime:   time.Now().UTC(),
	})

	if err != nil {
		log.Printf("Failed to fetch sleep data: %v", err)
		return
	}

	if len(res.DataPoints) == 0 {
		log.Println("No sleep data found in the last 24 hours.")
		return
	}

	for _, pt := range res.DataPoints {
		if pt.Sleep == nil {
			continue
		}
		log.Printf("found sleep source with id: %v\n", pt.Name)

		rec, err := b.GetRecord(pt.Name)
		if err != nil {
			log.Printf("failed to look up sleep log: %v", err)
			continue
		}

		endTime := pt.Sleep.Interval.EndTime.UTC().Format(time.RFC3339)

		if rec == nil && !IsSettled(pt.Sleep.Interval.EndTime, time.Now()) {
			log.Printf("sleep log %v ended at %v, waiting %v before the first post", pt.Name, endTime, SettleDelay)
			continue
		}

		if rec != nil {
			// already posted: only re-check sessions we have a message for, inside
			// the update window, whose end time changed (woke up, went back to sleep)
			withinWindow := rec.MessageTS != "" && time.Since(time.Unix(rec.PostedAt, 0)) < UpdateWindow
			if !withinWindow || rec.EndTime == endTime {
				log.Printf("sleep log with id %v has already been sent and is unchanged. skipping.", pt.Name)
				continue
			}
			log.Printf("sleep log %v changed (end %v -> %v), updating message", pt.Name, rec.EndTime, endTime)
		}

		// prepare the ai roast
		sleepLog := MakeSleepLogData(pt.Name, pt.Sleep, *b)
		sleepLogString, err := FormatSleepLog(sleepLog)
		if err != nil {
			sleepLogString = "failed to format sleep log"
		}

		messages := []AiMessage{
			{Role: "system", Content: GetSystemPrompt()},
			{Role: "system", Content: sleepLogString},
		}

		roast, err := b.AiClient.Complete(messages)
		if err != nil {
			log.Printf("failed to get ai roast: %v", err)
			continue
		}
		roastContent := roast.GetContent()
		log.Printf("roast for sleep log %v: %v", pt.Name, roastContent)

		// post the roast, or edit the earlier one
		var updCh, updTS string
		postedAt := time.Now().Unix()
		if rec != nil {
			updCh, updTS, postedAt = rec.ChannelID, rec.MessageTS, rec.PostedAt
		}
		channelID, ts, err := b.SendMessageToSlack(*pt.Sleep, roastContent, updCh, updTS)
		if err != nil {
			log.Printf("failed to send message to slack: %v", err)
			continue
		}
		log.Printf("sent roast for sleep log %v to slack", pt.Name)

		efficiency, err := pt.Sleep.Summary.CalculateEfficiency()
		if err != nil {
			log.Printf("failed to calculate efficiency for sleep log %v: %v", pt.Name, err)
			efficiency = 0
		}
		duration := pt.Sleep.Interval.EndTime.Sub(pt.Sleep.Interval.StartTime).Minutes()

		record := DbSleepRecord{
			DataPointName: pt.Name,
			Date:          LocalDate(pt.Sleep),
			Efficiency:    int(efficiency),
			Duration:      int(duration),
			ChannelID:     channelID,
			MessageTS:     ts,
			PostedAt:      postedAt,
			EndTime:       endTime,
		}
		if err := b.SaveMinimalSleepLog(record); err != nil {
			log.Printf("failed to save sleep log record: %v", err)
			continue
		}
		log.Printf("saved sleep log record for %v", pt.Name)
	}
}
