package appdb

import (
	"database/sql"
	"fmt"
	"math"
	"sort"
	"time"
)

// HitHour holds the connection attempts from blocked addresses in one full hour.
type HitHour struct {
	Hour      int64 // Unix time
	WebOpen   int64 // ports of websites, protection not active
	WebDenied int64 // ports of websites, protection active
	Other     int64 // all other ports
}

// HitDay is one chart column.
type HitDay struct {
	Day       string `json:"day"`
	WebOpen   int64  `json:"web_open"`
	WebDenied int64  `json:"web_denied"`
	Other     int64  `json:"other"`
}

// HitDays returns the sums per local day. span <= 0 means the whole history.
// live are sums that are not stored yet.
func HitDays(db *sql.DB, span int, live *HitHour) ([]HitDay, error) {
	since := "0000-00-00"
	if span > 0 {
		if err := db.QueryRow(`SELECT date('now','localtime', ?)`, fmt.Sprintf("-%d days", span)).Scan(&since); err != nil {
			return nil, err
		}
	}
	rows, err := db.Query(`
SELECT date(hour, 'unixepoch', 'localtime') AS day, SUM(web_open), SUM(web_denied), SUM(other)
FROM hits GROUP BY day HAVING day >= ? ORDER BY day`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HitDay{}
	for rows.Next() {
		var d HitDay
		if err := rows.Scan(&d.Day, &d.WebOpen, &d.WebDenied, &d.Other); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil || live == nil {
		return out, err
	}
	rows.Close()
	var day string
	if err := db.QueryRow(`SELECT date(?, 'unixepoch', 'localtime')`, live.Hour).Scan(&day); err != nil {
		return nil, err
	}
	if day < since {
		return out, nil
	}
	i := sort.Search(len(out), func(i int) bool { return out[i].Day >= day })
	if i == len(out) || out[i].Day != day {
		out = append(out, HitDay{})
		copy(out[i+1:], out[i:])
		out[i] = HitDay{Day: day}
	}
	out[i].WebOpen += live.WebOpen
	out[i].WebDenied += live.WebDenied
	out[i].Other += live.Other
	return out, nil
}

const (
	trendDays     = 7  // days to compare with
	trendMinDays  = 3  // fewer days say nothing about what is usual
	trendMinHits  = 10 // average attempts, below it percentages only confuse
	trendMinClock = "03:00:00"
)

// HitTrend compares the attempts of today with the average of the last days up to the
// same time, in percent. Only full hours count. nil means that there is no useful value.
// live are sums that are not stored yet.
func HitTrend(db *sql.DB, now time.Time, live *HitHour) (*int, error) {
	current := now.Unix() / 3600 * 3600
	var clock string
	if err := db.QueryRow(`SELECT time(?, 'unixepoch', 'localtime')`, current).Scan(&clock); err != nil {
		return nil, err
	}
	if clock < trendMinClock {
		return nil, nil
	}
	// Start of each day and the same time as now on that day, [0] is today.
	var start, end [trendDays + 1]int64
	for i := range start {
		back := fmt.Sprintf("-%d days", i)
		if err := db.QueryRow(`
SELECT CAST(strftime('%s', day, 'utc') AS INTEGER), CAST(strftime('%s', day || ' ' || ?, 'utc') AS INTEGER)
FROM (SELECT date(?, 'unixepoch', 'localtime', ?) AS day)`, clock, current, back).Scan(&start[i], &end[i]); err != nil {
			return nil, err
		}
	}
	// Hours without attempts have no row, so a gap can also mean that the counter was off.
	// The helper stores at least one row per day while it runs. So a day only counts if
	// there are rows within 24 hours before its start and after the compared time.
	const near = 24 * 3600
	var sums [trendDays + 1]int64
	var before, after [trendDays + 1]bool
	add := func(hour, n int64) {
		for i := range start {
			if hour >= start[i] && hour < end[i] {
				sums[i] += n
			}
			before[i] = before[i] || hour < start[i] && hour >= start[i]-near
			after[i] = after[i] || hour >= end[i] && hour < end[i]+near
		}
	}
	rows, err := db.Query(`SELECT hour, web_open + web_denied + other FROM hits WHERE hour >= ?`, start[trendDays]-near)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var hour, n int64
		if err := rows.Scan(&hour, &n); err != nil {
			return nil, err
		}
		add(hour, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if live != nil {
		add(live.Hour, live.WebOpen+live.WebDenied+live.Other)
	}
	if !before[0] {
		return nil, nil // the counter was turned on today
	}
	var total, days int64
	for i := 1; i <= trendDays; i++ {
		if before[i] && after[i] {
			total += sums[i]
			days++
		}
	}
	if days < trendMinDays || total < trendMinHits*days {
		return nil, nil
	}
	average := float64(total) / float64(days)
	percent := int(math.Round((float64(sums[0]) - average) / average * 100))
	return &percent, nil
}
