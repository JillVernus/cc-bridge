package requestlog

import (
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
)

func addViewTestLogs(t *testing.T) *Manager {
	t.Helper()
	m, err := NewManager(t.TempDir() + "/logs.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })

	start := time.Now().Add(-time.Hour)
	for i, row := range []RequestLog{
		{Model: "fine", Status: StatusCompleted, HTTPStatus: 200, FirstTokenDurationMs: 5000, DurationMs: 30000, SessionID: "3e06aaaad742"},
		{Model: "late-start", Status: StatusCompleted, HTTPStatus: 200, FirstTokenDurationMs: 5001, DurationMs: 6000},
		{Model: "long", Status: StatusCompleted, HTTPStatus: 200, DurationMs: 30001, ChannelName: "Relay_1"},
		{Model: "failed", Status: StatusError, HTTPStatus: 502, Error: "Upstream closed at 100%"},
		{Model: "failed-late", Status: StatusTimeout, DurationMs: 90000},
		{Model: "moved-on", Status: StatusFailover, HTTPStatus: 429, FailoverInfo: "429:QUOTA_EXHAUSTED"},
		{Model: "waited", Status: StatusRetryWait, HTTPStatus: 429},
		{Model: "running", ResponseModel: "gpt-real", Status: StatusPending},
	} {
		row.InitialTime = start.Add(time.Duration(i) * time.Second)
		if err := m.Add(&row); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func modelsOf(answer *RequestLogListResponse) string {
	var models []string
	for _, row := range answer.Requests {
		models = append(models, row.Model)
	}
	return strings.Join(models, " ")
}

func TestLogViews(t *testing.T) {
	m := addViewTestLogs(t)
	for _, test := range []struct {
		name   string
		filter RequestLogFilter
		want   string
		total  int64
		views  *LogViewCounts
	}{
		{"all", RequestLogFilter{View: LogViewAll}, "running waited moved-on failed-late failed long late-start fine", 8, &LogViewCounts{8, 4, 3}},
		{"problems", RequestLogFilter{View: LogViewProblems}, "waited moved-on failed-late failed", 4, &LogViewCounts{8, 4, 3}},
		{"slow", RequestLogFilter{View: LogViewSlow}, "failed-late long late-start", 3, &LogViewCounts{8, 4, 3}},
		{"counts follow the other filters", RequestLogFilter{View: LogViewSlow, Search: "late"}, "failed-late late-start", 2, &LogViewCounts{2, 1, 2}},
		{"no match", RequestLogFilter{View: LogViewSlow, Search: "nothing"}, "", 0, &LogViewCounts{}},
		{"a page knows the total", RequestLogFilter{View: LogViewProblems, Limit: 1}, "waited", 4, &LogViewCounts{8, 4, 3}},
		{"no counts unless asked", RequestLogFilter{Model: "fine"}, "fine", 1, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := m.GetRecent(&test.filter)
			if err != nil {
				t.Fatal(err)
			}
			if modelsOf(got) != test.want || got.Total != test.total {
				t.Errorf("got %q of %d, want %q of %d", modelsOf(got), got.Total, test.want, test.total)
			}
			if (got.Views == nil) != (test.views == nil) || (got.Views != nil && *got.Views != *test.views) {
				t.Errorf("got counts %+v, want %+v", got.Views, test.views)
			}
		})
	}
}

func TestLogSearch(t *testing.T) {
	m := addViewTestLogs(t)
	for search, want := range map[string]string{
		"FAILED":          "failed-late failed",
		"gpt-real":        "running",
		"relay_1":         "long",
		"upstream closed": "failed",
		"quota_exhausted": "moved-on",
		"3e06...d742":     "fine",
		"502":             "failed",
		"429":             "waited moved-on",
		"100%":            "failed",
		"%":               "failed",
		"_":               "moved-on long",
		`\`:               "",
	} {
		t.Run(search, func(t *testing.T) {
			got, err := m.GetRecent(&RequestLogFilter{Search: search})
			if err != nil {
				t.Fatal(err)
			}
			if modelsOf(got) != want {
				t.Errorf("got %q, want %q", modelsOf(got), want)
			}
		})
	}
}

func TestLogSearchUsesPostgresPlaceholders(t *testing.T) {
	condition, args := logSearchCondition("x")
	m := &Manager{dialect: database.DialectPostgreSQL}
	query := m.convertQuery(condition)
	if strings.Contains(query, "?") || strings.Count(query, "$") != len(args) {
		t.Errorf("%d arguments for %s", len(args), query)
	}
}
