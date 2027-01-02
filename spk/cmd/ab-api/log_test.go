package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogFromSeveralFiles(t *testing.T) {
	e := newHitsEnv(t)
	dir := filepath.Join(e.root, "var/log")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	e.write("var/log/autoban.log", `2027-01-01 17:00:00 INFO run started
  more of it
2027-01-01 17:30:00 WARN source not loaded
2027-01-01 20:00:00 ERROR Block list could not be loaded.
`, 0o644)
	e.write("var/log/guard.log", `2027-01-01 01:00:00 exit code 0, ok
2027-01-01 17:21:55 exit code 3, dsm_no_answer
ab-helper: nginx: rules removed
2027-01-01 17:23:01 exit code 0, ok
2027-01-01 19:31:49 exit code 3, self_test_failed
2027-01-01 19:31:50 turned off (self_test_failed)
2027-01-01 21:00:00 exit code 3, autoblock_off
2027-01-02 08:00:00 exit code 0, ok
2027-01-02 09:00:00 rules removed (turned off), exit code 0
2027-01-02 10:00:00 exit code 3, something_new
`, 0o644)
	e.write("var/log/counter.log", "2027-01-01 18:00:00 the helper ended, next attempt in 60 s\nnoise\n", 0o644)

	get := func() []logEntry {
		rec := httptest.NewRecorder()
		e.s.handleLog(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		var out struct{ Entries []logEntry }
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Entries == nil {
			t.Fatalf("%v: %s", err, rec.Body)
		}
		return out.Entries
	}
	var lines []string
	for _, x := range get() {
		lines = append(lines, x.Time+" "+x.Level+" "+x.Text)
	}
	want := `2027-01-01 01:00:00 INFO website protection active
2027-01-01 17:00:00 INFO run started
2027-01-01 17:00:00 INFO   more of it
2027-01-01 17:21:55 WARN website protection paused: DSM did not answer, active again at 17:23:01
2027-01-01 17:23:01 INFO website protection active
2027-01-01 17:30:00 WARN source not loaded
2027-01-01 18:00:00 WARN counter: the helper ended, next attempt in 60 s
2027-01-01 19:31:49 WARN website protection paused: the self-test failed
2027-01-01 19:31:50 WARN website protection turned off by AutoBan: the self-test failed
2027-01-01 20:00:00 ERROR Block list could not be loaded.
2027-01-01 21:00:00 INFO website protection paused: auto block is turned off in DSM, active again at 2027-01-02 08:00:00
2027-01-02 08:00:00 INFO website protection active
2027-01-02 09:00:00 INFO website protection off, rules removed
2027-01-02 10:00:00 WARN website protection paused: something_new`
	if got := strings.Join(lines, "\n"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	rec := httptest.NewRecorder()
	e.s.handleLog(rec, httptest.NewRequest(http.MethodPost, "/", nil))
	if rec.Code != http.StatusOK || len(get()) != 0 {
		t.Errorf("not empty after clearing: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "guard.log")); err != nil {
		t.Error("the file must stay:", err)
	}
}
