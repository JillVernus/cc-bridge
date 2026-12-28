package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gin-gonic/gin"
)

func TestChannelSuspensions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logs, err := requestlog.NewManager(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() { logs.Close() })

	router := gin.New()
	router.GET("/suspensions", GetChannelSuspensions(logs))
	router.DELETE("/suspensions", ClearChannelSuspension(logs))
	request := func(method, query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, "/suspensions"+query, nil))
		return w
	}
	listed := func() []requestlog.ChannelSuspension {
		t.Helper()
		var body struct {
			Suspensions []requestlog.ChannelSuspension `json:"suspensions"`
		}
		w := request(http.MethodGet, "")
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK || body.Suspensions == nil {
			t.Fatalf("GET = %d %s, want a list (%v)", w.Code, w.Body.String(), err)
		}
		return body.Suspensions
	}

	if got := listed(); len(got) != 0 {
		t.Fatalf("suspensions = %+v, want none", got)
	}
	for _, s := range []struct {
		pool  string
		until time.Duration
	}{{"responses", time.Hour}, {"gemini", time.Hour}, {"chat", -time.Hour}} {
		if err := logs.SuspendChannel(3, s.pool, time.Now().Add(s.until), "429 quota"); err != nil {
			t.Fatalf("SuspendChannel: %v", err)
		}
	}
	if got := listed(); len(got) != 2 || got[0].Reason != "429 quota" || got[0].ChannelID != 3 {
		t.Fatalf("suspensions = %+v, want the two that still last", got)
	}

	for _, tt := range []struct {
		name, query string
		code        int
	}{
		{"no pool", "?index=3", http.StatusBadRequest},
		{"unknown pool", "?type=other&index=3", http.StatusBadRequest},
		{"no number", "?type=gemini", http.StatusBadRequest},
		{"negative number", "?type=gemini&index=-1", http.StatusBadRequest},
		{"one pool", "?type=gemini&index=3", http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if w := request(http.MethodDelete, tt.query); w.Code != tt.code {
				t.Fatalf("DELETE = %d %s, want %d", w.Code, w.Body.String(), tt.code)
			}
		})
	}
	if got := listed(); len(got) != 1 || got[0].ChannelType != "responses" {
		t.Fatalf("suspensions = %+v, want only the Responses one", got)
	}
}
