package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

func TestDebugLogConfigHandlers_RevisionStatusAndValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfgManager := newTestConfigManagerWithConfig(t, config.Config{})

	now := time.Now().UTC().Truncate(time.Second)
	deps := DebugLogConfigDeps{
		StatusProvider: func(ctx context.Context) requestlog.ArchiveWorkerStatus {
			pending := int64(7)
			return requestlog.ArchiveWorkerStatus{
				ArchiveConfigured:        true,
				ArchiveConnected:         true,
				ArchiveSchemaReady:       true,
				ArchiveLastSuccessAt:     &now,
				ArchiveLastErrorCategory: "",
				ArchivePendingCount:      &pending,
				ArchiveOldestPendingAt:   &now,
			}
		},
		UserExists: func(ctx context.Context, userID string) (bool, error) {
			return userID == "user-1", nil
		},
	}

	router := gin.New()
	router.GET("/api/config/debug-log", GetDebugLogConfigWithDeps(cfgManager, deps))
	router.PUT("/api/config/debug-log", UpdateDebugLogConfigWithDeps(cfgManager, deps))

	// GET returns revision + read-only status + empty selector arrays.
	getRec := httptest.NewRecorder()
	router.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/config/debug-log", nil))
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200, body=%s", getRec.Code, getRec.Body.String())
	}
	var getPayload map[string]any
	if err := json.Unmarshal(getRec.Body.Bytes(), &getPayload); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	rev0 := int64(getPayload["revision"].(float64))
	if getPayload["archiveConfigured"] != true || getPayload["archiveSchemaReady"] != true {
		t.Fatalf("unexpected archive status: %+v", getPayload)
	}
	if int64(getPayload["archivePendingCount"].(float64)) != 7 {
		t.Fatalf("unexpected pending count: %+v", getPayload)
	}

	// Unknown user ID fails with 400.
	badUserBody, _ := json.Marshal(map[string]any{
		"archiveUserIds":   []string{"missing-user"},
		"expectedRevision": rev0,
	})
	badUserRec := httptest.NewRecorder()
	reqBadUser := httptest.NewRequest(http.MethodPut, "/api/config/debug-log", bytes.NewReader(badUserBody))
	reqBadUser.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(badUserRec, reqBadUser)
	if badUserRec.Code != http.StatusBadRequest {
		t.Fatalf("unknown user status = %d, want 400, body=%s", badUserRec.Code, badUserRec.Body.String())
	}

	// Negative API key ID fails with 400.
	badKeyBody, _ := json.Marshal(map[string]any{
		"archiveApiKeyIds": []int64{-1},
		"expectedRevision": rev0,
	})
	badKeyRec := httptest.NewRecorder()
	reqBadKey := httptest.NewRequest(http.MethodPut, "/api/config/debug-log", bytes.NewReader(badKeyBody))
	reqBadKey.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(badKeyRec, reqBadKey)
	if badKeyRec.Code != http.StatusBadRequest {
		t.Fatalf("negative key status = %d, want 400, body=%s", badKeyRec.Code, badKeyRec.Body.String())
	}

	// Valid update with expectedRevision succeeds and increments revision.
	okBody, _ := json.Marshal(map[string]any{
		"archiveUserIds":   []string{"user-1"},
		"archiveApiKeyIds": []int64{0, 101},
		"expectedRevision": rev0,
	})
	okRec := httptest.NewRecorder()
	reqOK := httptest.NewRequest(http.MethodPut, "/api/config/debug-log", bytes.NewReader(okBody))
	reqOK.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(okRec, reqOK)
	if okRec.Code != http.StatusOK {
		t.Fatalf("valid PUT status = %d, want 200, body=%s", okRec.Code, okRec.Body.String())
	}
	var okPayload map[string]any
	if err := json.Unmarshal(okRec.Body.Bytes(), &okPayload); err != nil {
		t.Fatalf("decode PUT: %v", err)
	}
	rev1 := int64(okPayload["revision"].(float64))
	if rev1 <= rev0 {
		t.Fatalf("expected revision to increase from %d, got %d", rev0, rev1)
	}

	// Stale expectedRevision fails with 409 Conflict.
	staleBody, _ := json.Marshal(map[string]any{
		"archiveUserIds":   []string{},
		"expectedRevision": rev0,
	})
	staleRec := httptest.NewRecorder()
	reqStale := httptest.NewRequest(http.MethodPut, "/api/config/debug-log", bytes.NewReader(staleBody))
	reqStale.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(staleRec, reqStale)
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("stale PUT status = %d, want 409, body=%s", staleRec.Code, staleRec.Body.String())
	}

	// Explicit [] clears selectors on fresh revision.
	clearBody, _ := json.Marshal(map[string]any{
		"archiveUserIds":   []string{},
		"archiveApiKeyIds": []int64{},
		"expectedRevision": rev1,
	})
	clearRec := httptest.NewRecorder()
	reqClear := httptest.NewRequest(http.MethodPut, "/api/config/debug-log", bytes.NewReader(clearBody))
	reqClear.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(clearRec, reqClear)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("clear PUT status = %d, want 200, body=%s", clearRec.Code, clearRec.Body.String())
	}
	gotCfg := cfgManager.GetDebugLogConfig()
	if len(gotCfg.ArchiveUserIDs) != 0 || len(gotCfg.ArchiveAPIKeyIDs) != 0 {
		t.Fatalf("expected cleared selectors, got %+v", gotCfg)
	}
}

func TestRequestLogHandler_GetDebugLogArchiveAuthAnd503Vs404(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	userKey := int64(101)
	otherKey := int64(202)
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "owned-archived", APIKeyID: &userKey})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "other-archived", APIKeyID: &otherKey})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "owned-unmarked", APIKeyID: &userKey})

	if _, err := mgr.GetDB().Exec(`UPDATE request_logs SET has_archived_debug = TRUE WHERE id IN ('owned-archived', 'other-archived')`); err != nil {
		t.Fatalf("mark archived: %v", err)
	}

	user := webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}
	admin := webauth.CurrentUser{ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin}

	// Cross-user access must return 404 before touching Archive.
	crossRec := performRequestLogHandlerRequest(handler, user, http.MethodGet, "/api/logs/other-archived/debug", nil)
	if crossRec.Code != http.StatusNotFound {
		t.Fatalf("cross-user archived log status = %d, want 404, body=%s", crossRec.Code, crossRec.Body.String())
	}

	// Unmarked miss returns 404.
	unmarkedRec := performRequestLogHandlerRequest(handler, user, http.MethodGet, "/api/logs/owned-unmarked/debug", nil)
	if unmarkedRec.Code != http.StatusNotFound {
		t.Fatalf("unmarked miss status = %d, want 404, body=%s", unmarkedRec.Code, unmarkedRec.Body.String())
	}

	// Archived miss when Archive is unconfigured/offline returns 503 with safe code (no driver error text).
	for _, actor := range []webauth.CurrentUser{user, admin} {
		rec := performRequestLogHandlerRequest(handler, actor, http.MethodGet, "/api/logs/owned-archived/debug", nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s archived unavailable status = %d, want 503, body=%s", actor.Role, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "archive_unavailable") {
			t.Fatalf("expected safe archive_unavailable code, got %s", rec.Body.String())
		}
	}
}

type handlerArchivedRow struct {
	requestID              string
	requestMethod          string
	requestPath            string
	requestHeaders         []byte
	requestRemovedHeaders  []byte
	requestModifiedHeaders []byte
	requestBody            []byte
	requestBodySize        int64
	responseStatus         int64
	responseHeaders        []byte
	responseBody           []byte
	responseBodySize       int64
	createdAt              time.Time
}

type handlerArchiveStubDriver struct {
	mu   sync.Mutex
	rows map[string]handlerArchivedRow
}

var (
	handlerStubOnce sync.Once
	handlerStubDrv  = &handlerArchiveStubDriver{rows: map[string]handlerArchivedRow{}}
)

func (d *handlerArchiveStubDriver) Open(name string) (driver.Conn, error) {
	return &handlerStubConn{drv: d}, nil
}

type handlerStubConn struct{ drv *handlerArchiveStubDriver }

func (c *handlerStubConn) Prepare(query string) (driver.Stmt, error) { return nil, nil }
func (c *handlerStubConn) Close() error                              { return nil }
func (c *handlerStubConn) Begin() (driver.Tx, error)                 { return nil, nil }
func (c *handlerStubConn) Ping(ctx context.Context) error            { return nil }

func (c *handlerStubConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.Contains(query, "pg_catalog.version"):
		return &handlerStubRows{cols: []string{"version"}, rows: [][]driver.Value{{"PostgreSQL 16.0"}}}, nil
	case strings.Contains(query, "n.nspname = 'public'"):
		return &handlerStubRows{cols: []string{"exists"}, rows: [][]driver.Value{{false}}}, nil
	case strings.Contains(query, "n.nspname = 'cc_archive'"):
		return &handlerStubRows{cols: []string{"oid"}, rows: [][]driver.Value{{int64(2002)}}}, nil
	case strings.Contains(query, "contype = 'f'"):
		return &handlerStubRows{cols: []string{"exists"}, rows: [][]driver.Value{{false}}}, nil
	case strings.Contains(query, "contype = 'p'"):
		return &handlerStubRows{cols: []string{"cols"}, rows: [][]driver.Value{{"request_id"}}}, nil
	case strings.Contains(query, "FROM pg_catalog.pg_attribute"):
		cols := [][]driver.Value{
			{"request_id", "text", true},
			{"request_method", "text", true},
			{"request_path", "text", true},
			{"request_headers", "bytea", false},
			{"request_removed_headers", "bytea", false},
			{"request_modified_headers", "bytea", false},
			{"request_body", "bytea", false},
			{"request_body_size", "integer", false},
			{"response_status", "integer", false},
			{"response_headers", "bytea", false},
			{"response_body", "bytea", false},
			{"response_body_size", "integer", false},
			{"created_at", "timestamp with time zone", false},
			{"capture_seq", "bigint", true},
			{"local_purge_seq", "bigint", true},
		}
		return &handlerStubRows{cols: []string{"attname", "format_type", "attnotnull"}, rows: cols}, nil
	case strings.Contains(query, "FROM cc_archive.request_debug_logs"):
		reqID, _ := args[0].Value.(string)
		c.drv.mu.Lock()
		r, ok := c.drv.rows[reqID]
		c.drv.mu.Unlock()
		cols := []string{
			"request_id", "request_method", "request_path",
			"request_headers", "request_removed_headers", "request_modified_headers",
			"request_body", "request_body_size",
			"response_status", "response_headers", "response_body", "response_body_size",
			"created_at",
		}
		if !ok {
			return &handlerStubRows{cols: cols}, nil
		}
		return &handlerStubRows{
			cols: cols,
			rows: [][]driver.Value{{
				r.requestID, r.requestMethod, r.requestPath,
				r.requestHeaders, r.requestRemovedHeaders, r.requestModifiedHeaders,
				r.requestBody, r.requestBodySize,
				r.responseStatus, r.responseHeaders, r.responseBody, r.responseBodySize,
				r.createdAt,
			}},
		}, nil
	default:
		return nil, fmt.Errorf("unexpected stub query: %s", query)
	}
}

type handlerStubRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *handlerStubRows) Columns() []string { return r.cols }
func (r *handlerStubRows) Close() error      { return nil }
func (r *handlerStubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func TestRequestLogHandler_GetDebugLogArchivedSuccess_AdminRawVsUserBodyOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handlerStubOnce.Do(func() {
		sql.Register("handler_stub_archive_pg", handlerStubDrv)
	})

	handler, mgr := newRequestLogHandlerScopeTest(t)
	userKey := int64(101)
	now := time.Now().UTC().Truncate(time.Second)

	captureArchivedRow := func(id string, httpStatus int, upstreamErr string) {
		addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{
			ID:            id,
			APIKeyID:      &userKey,
			HTTPStatus:    httpStatus,
			ChannelName:   "Secret-Upstream-Channel",
			UpstreamError: upstreamErr,
		})
		if err := mgr.AddDebugLog(&requestlog.DebugLogEntry{
			RequestID:              id,
			RequestMethod:          "POST",
			RequestPath:            "/v1/messages",
			RequestHeaders:         map[string]string{"Authorization": "Bearer super-raw-secret"},
			RequestRemovedHeaders:  map[string]string{"X-Remove": "gone"},
			RequestModifiedHeaders: map[string]string{"X-Mod": "changed"},
			RequestBody:            `{"model":"claude-sonnet-4","input":"hi"}`,
			RequestBodySize:        39,
			ResponseStatus:         httpStatus,
			ResponseHeaders:        map[string]string{"Content-Type": "application/json", "Set-Cookie": "raw-resp-cookie"},
			ResponseBody:           `{"channel":"Secret-Upstream-Channel","ok":true}`,
			ResponseBodySize:       47,
			CreatedAt:              now,
		}); err != nil {
			t.Fatalf("AddDebugLog %s: %v", id, err)
		}

		var row handlerArchivedRow
		row.requestID = id
		row.createdAt = now
		if err := mgr.GetDB().QueryRow(
			`SELECT request_method, request_path, request_headers, request_removed_headers, request_modified_headers,
			        request_body, request_body_size, response_status, response_headers, response_body, response_body_size
			 FROM request_debug_logs WHERE request_id = ?`, id,
		).Scan(
			&row.requestMethod, &row.requestPath, &row.requestHeaders, &row.requestRemovedHeaders, &row.requestModifiedHeaders,
			&row.requestBody, &row.requestBodySize, &row.responseStatus, &row.responseHeaders, &row.responseBody, &row.responseBodySize,
		); err != nil {
			t.Fatalf("read captured debug blobs %s: %v", id, err)
		}
		handlerStubDrv.mu.Lock()
		handlerStubDrv.rows[id] = row
		handlerStubDrv.mu.Unlock()

		// Simulate archived state: local payload removed, parent marked has_archived_debug = TRUE.
		if _, err := mgr.GetDB().Exec(`DELETE FROM request_debug_logs WHERE request_id = ?`, id); err != nil {
			t.Fatalf("delete local debug %s: %v", id, err)
		}
		if _, err := mgr.GetDB().Exec(`UPDATE request_logs SET has_archived_debug = TRUE WHERE id = ?`, id); err != nil {
			t.Fatalf("mark has_archived_debug %s: %v", id, err)
		}
	}

	captureArchivedRow("arc-ok-1", http.StatusOK, "")
	captureArchivedRow("arc-err-1", http.StatusBadGateway, "dial upstream secret.internal failed")

	mgr.ConfigureArchive(requestlog.ArchiveConfig{
		DatabaseURL: "postgres://stub:secret@archive.local/db",
		DialPool: func(dsn string) (*sql.DB, error) {
			return sql.Open("handler_stub_archive_pg", dsn)
		},
	})
	t.Cleanup(func() {
		mgr.CloseArchive(context.Background())
	})

	user := webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}
	admin := webauth.CurrentUser{ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin}

	// Admin gets full raw headers & unredacted body from Archive fallback.
	adminRec := performRequestLogHandlerRequest(handler, admin, http.MethodGet, "/api/logs/arc-ok-1/debug", nil)
	if adminRec.Code != http.StatusOK {
		t.Fatalf("admin archived GET status = %d, want 200, body=%s", adminRec.Code, adminRec.Body.String())
	}
	var adminBody map[string]any
	if err := json.Unmarshal(adminRec.Body.Bytes(), &adminBody); err != nil {
		t.Fatalf("decode admin response: %v", err)
	}
	if adminBody["requestId"] != "arc-ok-1" {
		t.Fatalf("admin requestId = %v, want arc-ok-1", adminBody["requestId"])
	}
	rawReqHeaders, _ := adminBody["requestHeadersRaw"].(map[string]any)
	if rawReqHeaders["Authorization"] != "Bearer super-raw-secret" {
		t.Fatalf("admin missing raw request headers: %v", adminBody["requestHeadersRaw"])
	}
	rawRespHeaders, _ := adminBody["responseHeadersRaw"].(map[string]any)
	if rawRespHeaders["Set-Cookie"] != "raw-resp-cookie" {
		t.Fatalf("admin missing raw response headers: %v", adminBody["responseHeadersRaw"])
	}
	if _, ok := adminBody["requestRemovedHeaders"].(map[string]any); !ok {
		t.Fatalf("admin missing requestRemovedHeaders: %v", adminBody)
	}
	if _, ok := adminBody["requestModifiedHeaders"].(map[string]any); !ok {
		t.Fatalf("admin missing requestModifiedHeaders: %v", adminBody)
	}
	if respStr, _ := adminBody["responseBody"].(string); !strings.Contains(respStr, "Secret-Upstream-Channel") {
		t.Fatalf("admin responseBody expected unredacted channel name, got %q", respStr)
	}

	// Owning user gets ONLY requestId, requestBody, and redacted responseBody (zero header maps).
	userRec := performRequestLogHandlerRequest(handler, user, http.MethodGet, "/api/logs/arc-ok-1/debug", nil)
	if userRec.Code != http.StatusOK {
		t.Fatalf("user archived GET status = %d, want 200, body=%s", userRec.Code, userRec.Body.String())
	}
	var userBody map[string]any
	if err := json.Unmarshal(userRec.Body.Bytes(), &userBody); err != nil {
		t.Fatalf("decode user response: %v", err)
	}
	for _, forbidden := range []string{"requestHeaders", "requestHeadersRaw", "requestRemovedHeaders", "requestModifiedHeaders", "responseHeaders", "responseHeadersRaw"} {
		if _, exists := userBody[forbidden]; exists {
			t.Fatalf("user archived GET leaked forbidden field %q: %v", forbidden, userBody)
		}
	}
	// Hidden mappings also use the requested model in archived debug bodies.
	if userBody["requestBody"] != `{"model":"claude-sonnet","input":"hi"}` {
		t.Fatalf("user archived GET requestBody = %v", userBody["requestBody"])
	}
	if respStr, _ := userBody["responseBody"].(string); strings.Contains(respStr, "Secret-Upstream-Channel") {
		t.Fatalf("user archived GET did not redact channel name: %q", respStr)
	}

	// Owning user reading an archived upstream 502 error receives safe error code envelope instead of raw upstream body.
	userErrRec := performRequestLogHandlerRequest(handler, user, http.MethodGet, "/api/logs/arc-err-1/debug", nil)
	if userErrRec.Code != http.StatusOK {
		t.Fatalf("user archived error GET status = %d, want 200, body=%s", userErrRec.Code, userErrRec.Body.String())
	}
	var userErrBody map[string]any
	if err := json.Unmarshal(userErrRec.Body.Bytes(), &userErrBody); err != nil {
		t.Fatalf("decode user error response: %v", err)
	}
	if userErrBody["responseBody"] != `{"error":{"code":"upstream_502"}}` {
		t.Fatalf("user archived error responseBody = %v, want upstream_502 code JSON", userErrBody["responseBody"])
	}
}
