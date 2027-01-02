package main

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The log of the UI is put together from several files when it is opened:
// autoban.log (runs), guard.log (website protection) and counter.log (problems
// of the counter). The files themselves stay as they are for the support data.

type logEntry struct {
	Time  string `json:"time"`
	Level string `json:"level"`
	Text  string `json:"text"`
}

var (
	logLine      = regexp.MustCompile(`^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d) (.*)$`)
	logLevel     = regexp.MustCompile(`^(ERROR|WARN|INFO|DEBUG) (.*)$`)
	guardCheck   = regexp.MustCompile(`^exit code (\d+), (.+)$`)
	guardRemoved = regexp.MustCompile(`^rules removed \((.+)\), exit code (\d+)$`)
	guardOff     = regexp.MustCompile(`^turned off \(([^)]+)\)`)
)

var guardReasons = map[string]string{
	"autoblock_off":         "auto block is turned off in DSM",
	"list_empty":            "the block list is empty",
	"nginx_not_running":     "the web server is not running",
	"nginx_config_broken":   "the configuration of the web server is broken",
	"db_unreadable":         "the block list could not be read",
	"allow_list_unreadable": "the allow list could not be read",
	"dsm_no_answer":         "DSM did not answer",
	"dsm_silent":            "DSM did not answer",
	"shutting_down":         "the system is shutting down",
	"too_slow":              "the device is too slow or busy",
	"too_many_rules":        "the block list is too long",
	"not_confirmed":         "not confirmed in time",
	"no_nginx_hook":         "not supported by this DSM",
	"self_test_failed":      "the self-test failed",
}

func guardReason(code string) string {
	if text, ok := guardReasons[code]; ok {
		return text
	}
	return code
}

// runLog reads autoban.log. Lines without a time belong to the entry above.
func runLog(text string) []logEntry {
	var out []logEntry
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		e := logEntry{Level: "INFO", Text: line}
		if len(out) > 0 {
			e.Time, e.Level = out[len(out)-1].Time, out[len(out)-1].Level
		}
		if m := logLine.FindStringSubmatch(line); m != nil {
			e = logEntry{Time: m[1], Level: "INFO", Text: m[2]}
			if l := logLevel.FindStringSubmatch(m[2]); l != nil {
				e.Level, e.Text = l[1], l[2]
			}
		}
		out = append(out, e)
	}
	return out
}

// guardLog turns the short notes of the guard into readable entries. Messages of
// the helper have no time and are left out, they are for the support data.
func guardLog(text string) []logEntry {
	var out []logEntry
	var paused []int // entries that wait for the end of the pause
	add := func(time, level, text string) {
		out = append(out, logEntry{Time: time, Level: level, Text: text})
	}
	for _, line := range strings.Split(text, "\n") {
		m := logLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		at, msg := m[1], m[2]
		if c := guardCheck.FindStringSubmatch(msg); c != nil {
			rc, reason := c[1], c[2]
			switch {
			case rc == "0":
				// The end is part of the entry, so that a warning alone tells how long it took.
				for _, i := range paused {
					end := at
					if out[i].Time[:10] == at[:10] {
						end = at[11:]
					}
					out[i].Text += ", active again at " + end
				}
				paused = nil
				if reason == "kept_previous" {
					add(at, "WARN", "website protection: the new rules did not work, the previous ones stay active")
				} else {
					add(at, "INFO", "website protection active")
				}
			case rc == "4":
				add(at, "WARN", "website protection: the rules could not be removed yet, next attempt follows ("+guardReason(reason)+")")
			default:
				level := "WARN"
				if reason == "autoblock_off" || reason == "list_empty" || reason == "shutting_down" {
					level = "INFO"
				}
				add(at, level, "website protection paused: "+guardReason(reason))
				paused = append(paused, len(out)-1)
			}
		} else if c := guardRemoved.FindStringSubmatch(msg); c != nil {
			switch {
			case c[2] != "0":
				add(at, "WARN", "website protection: the rules could not be removed yet, next attempt follows")
			case c[1] == "turned off":
				paused = nil
				add(at, "INFO", "website protection off, rules removed")
			case c[1] == "app.db not readable":
				add(at, "WARN", "website protection paused: the settings could not be read")
				paused = append(paused, len(out)-1)
			}
		} else if c := guardOff.FindStringSubmatch(msg); c != nil {
			paused = nil
			add(at, "WARN", "website protection turned off by AutoBan: "+guardReason(c[1]))
		} else if strings.HasPrefix(msg, "limited for more than ") {
			add(at, "WARN", "website protection paused or incomplete for more than two hours")
		} else {
			add(at, "INFO", "website protection: "+msg)
		}
	}
	return out
}

// counterLog: the counter only writes down problems.
func counterLog(text string) []logEntry {
	var out []logEntry
	for _, line := range strings.Split(text, "\n") {
		if m := logLine.FindStringSubmatch(line); m != nil {
			out = append(out, logEntry{Time: m[1], Level: "WARN", Text: "counter: " + m[2]})
		}
	}
	return out
}

func (s *server) handleLog(w http.ResponseWriter, r *http.Request) {
	dir := filepath.Join(s.varDir, "log")
	files := []struct {
		name  string
		parse func(string) []logEntry
	}{{"autoban.log", runLog}, {"guard.log", guardLog}, {"counter.log", counterLog}}
	if r.Method == http.MethodPost {
		var errs []error
		for _, f := range files {
			path := filepath.Join(dir, f.name)
			// Emptied, not deleted: the guard and the counter keep their file open.
			if info, err := os.Stat(path); err == nil && info.Size() > 0 {
				errs = append(errs, os.Truncate(path, 0))
			}
		}
		if err := errors.Join(errs...); err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	entries := []logEntry{}
	for _, f := range files {
		if b, err := os.ReadFile(filepath.Join(dir, f.name)); err == nil {
			entries = append(entries, f.parse(string(b))...)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Time < entries[j].Time })
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}
