package stats

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"time"

	"betterpd/internal/config"
	"betterpd/internal/pd"

	_ "modernc.org/sqlite"
)

type DB struct {
	db *sql.DB
}

func OpenDB() (*DB, error) {
	dbPath := filepath.Join(config.ConfigDir(), "incidents.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("opening incidents database: %w", err)
	}

	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}

	return &DB{db: db}, nil
}

func migrate(db *sql.DB) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS incidents (
			id            TEXT PRIMARY KEY,
			title         TEXT NOT NULL,
			service_name  TEXT NOT NULL,
			urgency       TEXT NOT NULL,
			status        TEXT NOT NULL,
			created_at    TEXT NOT NULL,
			first_seen_at TEXT NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_incidents_created ON incidents(created_at);
		CREATE INDEX IF NOT EXISTS idx_incidents_service ON incidents(service_name);
	`)
	if err != nil {
		return fmt.Errorf("migrating incidents database: %w", err)
	}
	return nil
}

func (d *DB) Close() error {
	return d.db.Close()
}

func (d *DB) CountToday() int {
	y, m, day := time.Now().Date()
	start := time.Date(y, m, day, 0, 0, 0, 0, time.Local).UTC().Format(time.RFC3339)
	var count int
	d.db.QueryRow(`SELECT COUNT(*) FROM incidents WHERE first_seen_at >= ?`, start).Scan(&count)
	return count
}

func (d *DB) RecordIncidents(incidents []pd.Incident) error {
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO incidents (id, title, service_name, urgency, status, created_at, first_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET status = excluded.status
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, inc := range incidents {
		_, err := stmt.Exec(
			inc.ID, inc.Title, inc.ServiceName, inc.Urgency, inc.Status,
			inc.CreatedAt.UTC().Format(time.RFC3339), now,
		)
		if err != nil {
			return err
		}
	}

	return tx.Commit()
}

type Stats struct {
	Total       int
	AvgPerDay   float64
	BusiestDay  string
	BusiestCount int
	Days        int
	Services    []ServiceCount
	DaysOfWeek  []DayOfWeekCount
}

type ServiceCount struct {
	Name    string
	Count   int
	Percent float64
}

type DayOfWeekCount struct {
	Day   string
	Count int
	Avg   float64
}

func (d *DB) QueryStats(since, until time.Time) (Stats, error) {
	sinceStr := since.UTC().Format(time.RFC3339)
	untilStr := until.UTC().Format(time.RFC3339)
	days := int(until.Sub(since).Hours()/24)
	if days < 1 {
		days = 1
	}

	var s Stats
	s.Days = days

	err := d.db.QueryRow(
		`SELECT COUNT(*) FROM incidents WHERE created_at >= ? AND created_at < ?`,
		sinceStr, untilStr,
	).Scan(&s.Total)
	if err != nil {
		return s, err
	}

	if s.Total == 0 {
		return s, nil
	}

	s.AvgPerDay = float64(s.Total) / float64(days)

	// Busiest calendar day
	var busiestDate string
	err = d.db.QueryRow(`
		SELECT DATE(created_at) as d, COUNT(*) as c
		FROM incidents WHERE created_at >= ? AND created_at < ?
		GROUP BY d ORDER BY c DESC LIMIT 1
	`, sinceStr, untilStr).Scan(&busiestDate, &s.BusiestCount)
	if err != nil && err != sql.ErrNoRows {
		return s, err
	}
	if busiestDate != "" {
		if t, err := time.Parse("2006-01-02", busiestDate); err == nil {
			s.BusiestDay = t.Format("Mon Jan 2")
		}
	}

	// Top services
	rows, err := d.db.Query(`
		SELECT service_name, COUNT(*) as c
		FROM incidents WHERE created_at >= ? AND created_at < ?
		GROUP BY service_name ORDER BY c DESC LIMIT 10
	`, sinceStr, untilStr)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		var sc ServiceCount
		if err := rows.Scan(&sc.Name, &sc.Count); err != nil {
			return s, err
		}
		sc.Percent = float64(sc.Count) / float64(s.Total) * 100
		s.Services = append(s.Services, sc)
	}
	if err := rows.Err(); err != nil {
		return s, err
	}

	// By day of week
	dowRows, err := d.db.Query(`
		SELECT
			CASE CAST(strftime('%w', created_at) AS INTEGER)
				WHEN 0 THEN 'Sun'
				WHEN 1 THEN 'Mon'
				WHEN 2 THEN 'Tue'
				WHEN 3 THEN 'Wed'
				WHEN 4 THEN 'Thu'
				WHEN 5 THEN 'Fri'
				WHEN 6 THEN 'Sat'
			END as dow,
			COUNT(*) as c
		FROM incidents WHERE created_at >= ? AND created_at < ?
		GROUP BY dow ORDER BY c DESC
	`, sinceStr, untilStr)
	if err != nil {
		return s, err
	}
	defer dowRows.Close()

	for dowRows.Next() {
		var dc DayOfWeekCount
		if err := dowRows.Scan(&dc.Day, &dc.Count); err != nil {
			return s, err
		}
		weekdays := countWeekday(dc.Day, since, until)
		if weekdays > 0 {
			dc.Avg = float64(dc.Count) / float64(weekdays)
		}
		s.DaysOfWeek = append(s.DaysOfWeek, dc)
	}
	return s, dowRows.Err()
}

func countWeekday(abbr string, from, to time.Time) int {
	target := map[string]time.Weekday{
		"Sun": time.Sunday, "Mon": time.Monday, "Tue": time.Tuesday,
		"Wed": time.Wednesday, "Thu": time.Thursday, "Fri": time.Friday,
		"Sat": time.Saturday,
	}[abbr]

	count := 0
	d := from.Truncate(24 * time.Hour)
	end := to.Truncate(24 * time.Hour)
	for !d.After(end) {
		if d.Weekday() == target {
			count++
		}
		d = d.Add(24 * time.Hour)
	}
	return count
}
