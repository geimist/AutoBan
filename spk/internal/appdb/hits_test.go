package appdb

import (
	"path/filepath"
	"testing"
	"time"
)

func TestHitTrend(t *testing.T) {
	now := time.Date(2026, 6, 20, 12, 10, 0, 0, time.Local)
	// The helper counts in full hours of Unix time, also where the local time is off by 30 minutes.
	at := func(back, hour int) int64 {
		return time.Date(2026, 6, 20-back, hour, 0, 0, 0, time.Local).Unix() / 3600 * 3600
	}
	type row struct {
		back, hour int
		n          int64
	}
	// days returns 100 attempts up to noon for each day, and many after it.
	days := func(from, to int) []row {
		var out []row
		for i := from; i <= to; i++ {
			out = append(out, row{i, 1, 40}, row{i, 11, 60}, row{i, 12, 5000}, row{i, 23, 5000})
		}
		return out
	}
	value := func(n int) *int { return &n }
	for _, c := range []struct {
		name string
		now  time.Time
		rows []row
		live *HitHour
		want *int
	}{
		{"more", now, append(days(1, 8), row{0, 2, 118}), nil, value(18)},
		{"less", now, append(days(1, 8), row{0, 2, 50}), nil, value(-50)},
		{"nothing today", now, days(1, 8), nil, value(-100)},
		{"current hour is left out", now, append(days(1, 8), row{0, 2, 100}, row{0, 12, 900}), &HitHour{Hour: at(0, 12), Other: 900}, value(0)},
		{"last hour is not stored yet", now, append(days(1, 8), row{0, 2, 100}), &HitHour{Hour: at(0, 11), Other: 20}, value(20)},
		{"counter was off in between", now, append(append(days(1, 2), days(6, 8)...), row{0, 2, 100}), nil, value(0)},
		{"first day is not complete", now, append(days(1, 3), row{4, 23, 1}, row{0, 2, 100}), nil, value(0)},
		{"too few days", now, append(days(1, 3), row{0, 2, 100}), nil, nil},
		{"turned on today", now, append(days(2, 8), row{0, 2, 100}), nil, nil},
		{"early in the morning", now.Add(-10 * time.Hour), append(days(1, 8), row{0, 1, 100}), nil, nil},
		{"small numbers", now, []row{{5, 1, 1}, {4, 1, 1}, {3, 1, 1}, {2, 1, 1}, {1, 1, 1}, {0, 1, 9}}, nil, nil},
		{"empty", now, nil, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, err := Open(filepath.Join(t.TempDir(), "app.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, r := range c.rows {
				if _, err := db.Exec(`INSERT INTO hits VALUES(?,0,0,?)`, at(r.back, r.hour), r.n); err != nil {
					t.Fatal(err)
				}
			}
			got, err := HitTrend(db, c.now, c.live)
			if err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
				show := func(p *int) any {
					if p == nil {
						return "none"
					}
					return *p
				}
				t.Errorf("got %v, want %v", show(got), show(c.want))
			}
		})
	}
}
