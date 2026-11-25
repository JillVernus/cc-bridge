package requestlog

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
)

func newArchiveTestManager(t *testing.T) *Manager {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "archive_test.db")
	m, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	t.Cleanup(func() {
		m.CloseArchive(context.Background())
		_ = m.Close()
	})
	return m
}

func newSQLiteArchiveBackingDB(t *testing.T) *sql.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "archive_pg_sim.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite archive sim: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	// Attach an in-memory schema named cc_archive so the exact schema-qualified
	// table name `cc_archive.request_debug_logs` works in SQLite too.
	if _, err := db.Exec(`ATTACH DATABASE ':memory:' AS cc_archive`); err != nil {
		t.Fatalf("attach cc_archive: %v", err)
	}
	ddl := `
	CREATE TABLE cc_archive.request_debug_logs (
		request_id TEXT PRIMARY KEY,
		request_method TEXT NOT NULL,
		request_path TEXT NOT NULL,
		request_headers BLOB,
		request_removed_headers BLOB,
		request_modified_headers BLOB,
		request_body BLOB,
		request_body_size INTEGER,
		response_status INTEGER,
		response_headers BLOB,
		response_body BLOB,
		response_body_size INTEGER,
		created_at DATETIME,
		capture_seq BIGINT NOT NULL,
		local_purge_seq BIGINT NOT NULL DEFAULT 0
	);`
	if _, err := db.Exec(ddl); err != nil {
		t.Fatalf("create cc_archive.request_debug_logs: %v", err)
	}
	return db
}

func attachTestArchiveDB(m *Manager, archiveDB *sql.DB, selector ArchiveSelector, keyResolver func(context.Context, []string) ([]int64, error)) {
	state := m.ensureArchiveState()
	state.mu.Lock()
	defer state.mu.Unlock()
	state.configured = true
	state.db = archiveDB
	state.ownsDB = false
	state.connected = true
	state.schemaReady = true
	state.validator = func(ctx context.Context, db *sql.DB) error { return nil }
	state.upsertQuery = archiveUpsertSQL
	state.cfg = ArchiveConfig{
		DatabaseURL:         "postgres://user:secret@archive.local/db",
		Interval:            time.Minute,
		BatchSize:           200,
		MaxBatchesPerPass:   20,
		PassByteBudgetBytes: 128 * 1024 * 1024,
		SelectorProvider:    func() ArchiveSelector { return selector },
		UserKeyResolver:     keyResolver,
	}
}

func TestAddDebugLog_ParentAnchoredCaptureSeqAndLocalPurgeSeparation(t *testing.T) {
	m := newArchiveTestManager(t)

	if err := m.Add(&RequestLog{
		ID:          "req_seq_1",
		Status:      StatusCompleted,
		InitialTime: time.Now().UTC(),
		Type:        "claude",
		Model:       "claude-sonnet-4",
		Endpoint:    "/v1/messages",
	}); err != nil {
		t.Fatalf("Add request log: %v", err)
	}

	// Capture 1 -> parent debug_capture_seq=1, local capture_seq=1, local_purge_seq=0.
	if err := m.AddDebugLog(&DebugLogEntry{
		RequestID:      "req_seq_1",
		RequestMethod:  "POST",
		RequestPath:    "/v1/messages",
		RequestHeaders: map[string]string{"X-Test": "v1"},
		RequestBody:    "body-v1",
		ResponseStatus: 200,
		ResponseBody:   "resp-v1",
	}); err != nil {
		t.Fatalf("AddDebugLog v1: %v", err)
	}

	var parentSeq, localSeq, purgeSeq int64
	if err := m.db.QueryRow(`SELECT debug_capture_seq FROM request_logs WHERE id = ?`, "req_seq_1").Scan(&parentSeq); err != nil {
		t.Fatalf("query parent seq: %v", err)
	}
	if err := m.db.QueryRow(`SELECT capture_seq, local_purge_seq FROM request_debug_logs WHERE request_id = ?`, "req_seq_1").Scan(&localSeq, &purgeSeq); err != nil {
		t.Fatalf("query local seq: %v", err)
	}
	if parentSeq != 1 || localSeq != 1 || purgeSeq != 0 {
		t.Fatalf("got seqs (%d, %d, %d), want (1, 1, 0)", parentSeq, localSeq, purgeSeq)
	}

	// Age row and run body purge -> local_purge_seq increments while capture_seq stays 1.
	if _, err := m.db.Exec(`UPDATE request_debug_logs SET created_at = ? WHERE request_id = ?`, time.Now().Add(-48*time.Hour), "req_seq_1"); err != nil {
		t.Fatalf("age debug row: %v", err)
	}
	bodiesDeleted, _, err := m.PurgeExpiredDebugLogsTwoTier(1, 0)
	if err != nil || bodiesDeleted != 1 {
		t.Fatalf("PurgeExpiredDebugLogsTwoTier = (%d, %v), want bodiesDeleted=1", bodiesDeleted, err)
	}
	if err := m.db.QueryRow(`SELECT capture_seq, local_purge_seq FROM request_debug_logs WHERE request_id = ?`, "req_seq_1").Scan(&localSeq, &purgeSeq); err != nil {
		t.Fatalf("query local seq after body purge: %v", err)
	}
	if localSeq != 1 || purgeSeq != 1 {
		t.Fatalf("after body purge got (%d, %d), want (1, 1)", localSeq, purgeSeq)
	}

	// Header purge -> local_purge_seq increments to 2 while capture_seq stays 1.
	headersCleared, _, err := m.PurgeAllDebugLogHeaders()
	if err != nil || headersCleared != 1 {
		t.Fatalf("PurgeAllDebugLogHeaders = (%d, %v), want headersCleared=1", headersCleared, err)
	}
	// Note: row is deleted if empty, so add body and test PurgeAllDebugLogHeaders keeps row and increments purge seq.
	if err := m.AddDebugLog(&DebugLogEntry{
		RequestID:      "req_seq_1",
		RequestMethod:  "POST",
		RequestPath:    "/v1/messages",
		RequestHeaders: map[string]string{"X-Test": "v2"},
		RequestBody:    "body-v2",
		ResponseStatus: 200,
		ResponseBody:   "resp-v2",
	}); err != nil {
		t.Fatalf("AddDebugLog v2: %v", err)
	}
	if err := m.db.QueryRow(`SELECT debug_capture_seq FROM request_logs WHERE id = ?`, "req_seq_1").Scan(&parentSeq); err != nil {
		t.Fatalf("query parent seq v2: %v", err)
	}
	if err := m.db.QueryRow(`SELECT capture_seq, local_purge_seq FROM request_debug_logs WHERE request_id = ?`, "req_seq_1").Scan(&localSeq, &purgeSeq); err != nil {
		t.Fatalf("query local seq v2: %v", err)
	}
	if parentSeq != 2 || localSeq != 2 || purgeSeq != 0 {
		t.Fatalf("v2 got seqs (%d, %d, %d), want (2, 2, 0)", parentSeq, localSeq, purgeSeq)
	}

	if _, _, err := m.PurgeAllDebugLogHeaders(); err != nil {
		t.Fatalf("PurgeAllDebugLogHeaders v2: %v", err)
	}
	if err := m.db.QueryRow(`SELECT capture_seq, local_purge_seq FROM request_debug_logs WHERE request_id = ?`, "req_seq_1").Scan(&localSeq, &purgeSeq); err != nil {
		t.Fatalf("query local seq after header purge: %v", err)
	}
	if localSeq != 2 || purgeSeq != 1 {
		t.Fatalf("after header purge got (%d, %d), want (2, 1)", localSeq, purgeSeq)
	}
}

func TestArchiveConflictRule_AllArrivalOrders(t *testing.T) {
	type version struct {
		captureSeq int64
		purgeSeq   int64
		label      string
	}

	execUpsert := func(db *sql.DB, v version) {
		t.Helper()
		_, err := db.Exec(
			archiveUpsertSQL,
			"req_conflict",
			"POST",
			"/v1/messages",
			[]byte("hdr"),
			nil,
			nil,
			[]byte(v.label),
			len(v.label),
			200,
			[]byte("rhdr"),
			[]byte(v.label),
			len(v.label),
			time.Now().UTC(),
			v.captureSeq,
			v.purgeSeq,
		)
		if err != nil {
			t.Fatalf("upsert (%d,%d): %v", v.captureSeq, v.purgeSeq, err)
		}
	}

	readWinner := func(db *sql.DB) (int64, int64, string) {
		t.Helper()
		var cSeq, pSeq int64
		var body []byte
		if err := db.QueryRow(`SELECT capture_seq, local_purge_seq, request_body FROM cc_archive.request_debug_logs WHERE request_id = 'req_conflict'`).Scan(&cSeq, &pSeq, &body); err != nil {
			t.Fatalf("read winner: %v", err)
		}
		return cSeq, pSeq, string(body)
	}

	permute := func(items []version) [][]version {
		var res [][]version
		var back func(int)
		back = func(idx int) {
			if idx == len(items) {
				cp := make([]version, len(items))
				copy(cp, items)
				res = append(res, cp)
				return
			}
			for i := idx; i < len(items); i++ {
				items[idx], items[i] = items[i], items[idx]
				back(idx + 1)
				items[idx], items[i] = items[i], items[idx]
			}
		}
		back(0)
		return res
	}

	// Same capture: (1,0) vs (1,1) in both orders -> (1,0) wins.
	for _, order := range permute([]version{{1, 0, "intact-1"}, {1, 1, "purged-1"}}) {
		db := newSQLiteArchiveBackingDB(t)
		for _, v := range order {
			execUpsert(db, v)
		}
		c, p, lbl := readWinner(db)
		if c != 1 || p != 0 || lbl != "intact-1" {
			t.Fatalf("same-capture order %+v -> got (%d,%d,%s), want (1,0,intact-1)", order, c, p, lbl)
		}
	}

	// All 6 permutations of (1,0), (1,1), (2,1) -> intact (1,0) wins!
	for _, order := range permute([]version{{1, 0, "intact-1"}, {1, 1, "purged-1"}, {2, 1, "purged-2"}}) {
		db := newSQLiteArchiveBackingDB(t)
		for _, v := range order {
			execUpsert(db, v)
		}
		c, p, lbl := readWinner(db)
		if c != 1 || p != 0 || lbl != "intact-1" {
			t.Fatalf("cross-gen purged order %+v -> got (%d,%d,%s), want (1,0,intact-1)", order, c, p, lbl)
		}
	}

	// All 24 permutations of (1,0), (1,1), (2,0), (2,1) -> newer intact (2,0) wins!
	for _, order := range permute([]version{{1, 0, "intact-1"}, {1, 1, "purged-1"}, {2, 0, "intact-2"}, {2, 1, "purged-2"}}) {
		db := newSQLiteArchiveBackingDB(t)
		for _, v := range order {
			execUpsert(db, v)
		}
		c, p, lbl := readWinner(db)
		if c != 2 || p != 0 || lbl != "intact-2" {
			t.Fatalf("all-4 order %+v -> got (%d,%d,%s), want (2,0,intact-2)", order, c, p, lbl)
		}
	}
}

func TestArchiveWorker_GuardedDeleteMasterKeyZeroVsNullAndCutoverRead(t *testing.T) {
	m := newArchiveTestManager(t)
	archiveDB := newSQLiteArchiveBackingDB(t)

	masterKey := int64(0)
	userKey := int64(77)
	otherKey := int64(88)
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	for _, rec := range []*RequestLog{
		{ID: "req_master_0", Status: StatusCompleted, InitialTime: base, Type: "claude", Model: "claude-sonnet-4", Endpoint: "/v1/messages", APIKeyID: &masterKey},
		{ID: "req_forward_null", Status: StatusCompleted, InitialTime: base.Add(time.Second), Type: "claude", Model: "claude-sonnet-4", Endpoint: "/v1/messages", APIKeyID: nil},
		{ID: "req_target_user", Status: StatusCompleted, InitialTime: base.Add(2 * time.Second), Type: "claude", Model: "claude-sonnet-4", Endpoint: "/v1/messages", APIKeyID: &userKey},
		{ID: "req_other_user", Status: StatusCompleted, InitialTime: base.Add(3 * time.Second), Type: "claude", Model: "claude-sonnet-4", Endpoint: "/v1/messages", APIKeyID: &otherKey},
	} {
		if err := m.Add(rec); err != nil {
			t.Fatalf("Add %s: %v", rec.ID, err)
		}
		if err := m.AddDebugLog(&DebugLogEntry{
			RequestID:        rec.ID,
			RequestMethod:    "POST",
			RequestPath:      "/v1/messages",
			RequestHeaders:   map[string]string{"Authorization": "Bearer secret-" + rec.ID},
			RequestBody:      "body-" + rec.ID,
			RequestBodySize:  len("body-" + rec.ID),
			ResponseStatus:   200,
			ResponseHeaders:  map[string]string{"Content-Type": "application/json"},
			ResponseBody:     "resp-" + rec.ID,
			ResponseBodySize: len("resp-" + rec.ID),
		}); err != nil {
			t.Fatalf("AddDebugLog %s: %v", rec.ID, err)
		}
	}

	attachTestArchiveDB(m, archiveDB, ArchiveSelector{
		UserIDs:   []string{"target-user"},
		APIKeyIDs: []int64{0}, // Literal master key 0, must NOT match NULL forward-proxy rows.
	}, func(ctx context.Context, userIDs []string) ([]int64, error) {
		return []int64{userKey}, nil
	})

	// Simulate concurrent v2 capture between select and finalize using direct hook test:
	// First, test normal pass moves req_master_0 & req_target_user, leaves req_forward_null & req_other_user.
	if err := m.RunArchivePass(context.Background()); err != nil {
		t.Fatalf("RunArchivePass: %v", err)
	}

	if m.HasDebugLog("req_master_0") || m.HasDebugLog("req_target_user") {
		t.Fatalf("expected archived rows to be deleted locally; HasDebugLog must be local-only")
	}
	if !m.HasDebugLog("req_forward_null") || !m.HasDebugLog("req_other_user") {
		t.Fatalf("expected forward-proxy NULL and non-target user rows to stay on Primary")
	}

	// Verify list/detail/SSE reflect HasDebugData=true and HasArchivedDebug=true for archived rows.
	recMaster, err := m.GetByID("req_master_0")
	if err != nil || recMaster == nil || !recMaster.HasDebugData || !recMaster.HasArchivedDebug {
		t.Fatalf("GetByID req_master_0 = %+v, err=%v", recMaster, err)
	}
	recent, err := m.GetRecent(&RequestLogFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRecent: %v", err)
	}
	foundArchived := 0
	for _, r := range recent.Requests {
		if r.ID == "req_master_0" || r.ID == "req_target_user" {
			if !r.HasDebugData || !r.HasArchivedDebug {
				t.Fatalf("GetRecent row %s expected HasDebugData & HasArchivedDebug, got %+v", r.ID, r)
			}
			foundArchived++
		} else if r.HasArchivedDebug {
			t.Fatalf("non-target row %s should not be marked HasArchivedDebug", r.ID)
		}
	}
	if foundArchived != 2 {
		t.Fatalf("expected 2 archived rows in GetRecent, got %d", foundArchived)
	}
	sseComplete, err := m.getCompleteRecordForSSE("req_target_user")
	if err != nil || !sseComplete.HasDebugData || !sseComplete.HasArchivedDebug {
		t.Fatalf("getCompleteRecordForSSE = %+v, err=%v", sseComplete, err)
	}
	ssePartial, err := m.getPartialRecordForSSE("req_target_user")
	if err != nil || !ssePartial.HasDebugData || !ssePartial.HasArchivedDebug {
		t.Fatalf("getPartialRecordForSSE = %+v, err=%v", ssePartial, err)
	}

	// Read cutover via GetDebugLogContext succeeds transparently; GetDebugLog stays local-only (nil).
	localOnly, err := m.GetDebugLog("req_target_user")
	if err != nil || localOnly != nil {
		t.Fatalf("GetDebugLog should remain local-only nil, got (%+v, %v)", localOnly, err)
	}
	entry, err := m.GetDebugLogContext(context.Background(), "req_target_user")
	if err != nil || entry == nil || entry.RequestBody != "body-req_target_user" || entry.ResponseBody != "resp-req_target_user" {
		t.Fatalf("GetDebugLogContext fallback failed: entry=%+v, err=%v", entry, err)
	}

	// Guarded delete test: if v2 is captured before finalizePrimaryArchiveBatch runs for v1,
	// v2 stays on Primary while has_archived_debug is set TRUE.
	if err := m.AddDebugLog(&DebugLogEntry{
		RequestID:      "req_target_user",
		RequestMethod:  "POST",
		RequestPath:    "/v1/messages",
		RequestBody:    "body-v2",
		ResponseStatus: 200,
		ResponseBody:   "resp-v2",
	}); err != nil {
		t.Fatalf("AddDebugLog v2: %v", err)
	}
	staleRow := archiveDebugRow{
		requestID:     "req_target_user",
		captureSeq:    1, // stale snapshot; Primary now has capture_seq=2
		localPurgeSeq: 0,
	}
	if err := m.finalizePrimaryArchiveBatch(context.Background(), []archiveDebugRow{staleRow}); err != nil {
		t.Fatalf("finalizePrimaryArchiveBatch stale snapshot: %v", err)
	}
	if !m.HasDebugLog("req_target_user") {
		t.Fatalf("guarded delete must NOT delete concurrent v2 snapshot")
	}

	// Next pass archives v2 cleanly.
	if err := m.RunArchivePass(context.Background()); err != nil {
		t.Fatalf("RunArchivePass v2: %v", err)
	}
	if m.HasDebugLog("req_target_user") {
		t.Fatalf("expected v2 to be archived and deleted on next pass")
	}
	entryV2, err := m.GetDebugLogContext(context.Background(), "req_target_user")
	if err != nil || entryV2 == nil || entryV2.RequestBody != "body-v2" {
		t.Fatalf("expected archived v2 body, got %+v, err=%v", entryV2, err)
	}

	// Manager.Cleanup preserves has_archived_debug=TRUE rows and local request_debug_logs rows,
	// while deleting unmarked old rows without debug logs.
	if err := m.Add(&RequestLog{
		ID:          "req_old_unmarked",
		Status:      StatusCompleted,
		InitialTime: time.Now().AddDate(0, 0, -60),
		Type:        "claude",
		Model:       "claude-sonnet-4",
		Endpoint:    "/v1/messages",
	}); err != nil {
		t.Fatalf("Add old unmarked: %v", err)
	}
	if _, err := m.db.Exec(`UPDATE request_logs SET initial_time = ? WHERE id IN ('req_master_0', 'req_target_user', 'req_forward_null')`, time.Now().AddDate(0, 0, -60)); err != nil {
		t.Fatalf("age rows: %v", err)
	}
	deleted, err := m.Cleanup(30)
	if err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("Cleanup deleted = %d, want 1 (only req_old_unmarked)", deleted)
	}
	if rec, _ := m.GetByID("req_master_0"); rec == nil {
		t.Fatalf("Cleanup deleted has_archived_debug=TRUE row req_master_0")
	}
	if rec, _ := m.GetByID("req_forward_null"); rec == nil {
		t.Fatalf("Cleanup deleted row with local debug log")
	}
}

func TestArchiveWorker_ByteBudgetAndOversizedRowAndFailures(t *testing.T) {
	m := newArchiveTestManager(t)
	archiveDB := newSQLiteArchiveBackingDB(t)
	key := int64(5)

	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("req_budget_%d", i)
		if err := m.Add(&RequestLog{
			ID:          id,
			Status:      StatusCompleted,
			InitialTime: time.Now().UTC().Add(time.Duration(i) * time.Second),
			Type:        "claude",
			Model:       "claude-sonnet-4",
			Endpoint:    "/v1/messages",
			APIKeyID:    &key,
		}); err != nil {
			t.Fatalf("Add %s: %v", id, err)
		}
		payload := strings.Repeat("A", 1024)
		if err := m.AddDebugLog(&DebugLogEntry{
			RequestID:      id,
			RequestMethod:  "POST",
			RequestPath:    "/v1/messages",
			RequestBody:    payload,
			ResponseStatus: 200,
			ResponseBody:   payload,
		}); err != nil {
			t.Fatalf("AddDebugLog %s: %v", id, err)
		}
	}

	attachTestArchiveDB(m, archiveDB, ArchiveSelector{APIKeyIDs: []int64{key}}, nil)
	state := m.ensureArchiveState()
	state.mu.Lock()
	// Set byte budget tiny (1 byte) so the first oversized row makes progress and stops the pass immediately!
	state.cfg.PassByteBudgetBytes = 1
	state.cfg.BatchSize = 10
	state.cfg.MaxBatchesPerPass = 5
	state.mu.Unlock()

	if err := m.RunArchivePass(context.Background()); err != nil {
		t.Fatalf("RunArchivePass oversized first row: %v", err)
	}

	var archivedCount int
	if err := archiveDB.QueryRow(`SELECT COUNT(*) FROM cc_archive.request_debug_logs`).Scan(&archivedCount); err != nil {
		t.Fatalf("count archive: %v", err)
	}
	if archivedCount != 1 {
		t.Fatalf("expected exactly 1 oversized row transferred in first pass, got %d", archivedCount)
	}

	// Empty selectors must be an immediate no-op.
	state.mu.Lock()
	state.cfg.SelectorProvider = func() ArchiveSelector { return ArchiveSelector{} }
	state.mu.Unlock()
	if err := m.RunArchivePass(context.Background()); err != nil {
		t.Fatalf("empty selector pass: %v", err)
	}
	if err := archiveDB.QueryRow(`SELECT COUNT(*) FROM cc_archive.request_debug_logs`).Scan(&archivedCount); err != nil {
		t.Fatalf("count archive after noop: %v", err)
	}
	if archivedCount != 1 {
		t.Fatalf("expected empty selector to be no-op, got %d", archivedCount)
	}

	// Archive write failure leaves Primary untouched and sets safe error category.
	state.mu.Lock()
	state.cfg.SelectorProvider = func() ArchiveSelector { return ArchiveSelector{APIKeyIDs: []int64{key}} }
	state.cfg.PassByteBudgetBytes = 128 * 1024 * 1024
	state.upsertQuery = `INSERT INTO cc_archive.non_existent_table VALUES ($1)`
	state.mu.Unlock()

	if err := m.RunArchivePass(context.Background()); err == nil {
		t.Fatalf("expected error on broken archive table")
	}
	localCount, err := m.GetDebugLogCount()
	if err != nil || localCount != 3 {
		t.Fatalf("expected remaining 3 rows untouched on Primary after archive error, got (%d, %v)", localCount, err)
	}
	status := m.GetArchiveWorkerStatus(context.Background())
	if status.ArchiveLastErrorCategory == "" {
		t.Fatalf("expected safe error category to be populated")
	}
	if strings.Contains(status.ArchiveLastErrorCategory, "secret") || strings.Contains(status.ArchiveLastErrorCategory, "postgres://") {
		t.Fatalf("error category leaked DSN/secret: %q", status.ArchiveLastErrorCategory)
	}
	if status.ArchivePendingCount == nil || *status.ArchivePendingCount != 3 || status.ArchiveOldestPendingAt == nil {
		t.Fatalf("expected pending inventory count=3 and non-nil oldestPendingAt, got %+v", status)
	}

	// Restore valid upsert and test MaxBatchesPerPass=1 + BatchSize=2 leaves 1 row pending after 1 pass.
	state.mu.Lock()
	state.upsertQuery = archiveUpsertSQL
	state.cfg.BatchSize = 2
	state.cfg.MaxBatchesPerPass = 1
	state.mu.Unlock()
	if err := m.RunArchivePass(context.Background()); err != nil {
		t.Fatalf("RunArchivePass maxBatches=1: %v", err)
	}
	if count, _ := m.GetDebugLogCount(); count != 1 {
		t.Fatalf("expected 1 row remaining after 1 batch of 2, got %d", count)
	}
	if err := m.RunArchivePass(context.Background()); err != nil {
		t.Fatalf("RunArchivePass second pass: %v", err)
	}
	if count, _ := m.GetDebugLogCount(); count != 0 {
		t.Fatalf("expected 0 rows remaining after second pass, got %d", count)
	}
}

func TestArchiveWorker_PrimaryFailClosedGateAndNullVsEmptyBytes(t *testing.T) {
	// 1. Fail-closed gate when Primary lacks archive columns.
	dbPath := filepath.Join(t.TempDir(), "legacy_primary_gate.db")
	legacyDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = legacyDB.Close() })
	if _, err := legacyDB.Exec(`
		CREATE TABLE request_logs (id TEXT PRIMARY KEY, api_key_id INTEGER);
		CREATE TABLE request_debug_logs (request_id TEXT PRIMARY KEY, request_method TEXT NOT NULL, request_path TEXT NOT NULL);
		INSERT INTO request_logs (id, api_key_id) VALUES ('r1', 1);
		INSERT INTO request_debug_logs (request_id, request_method, request_path) VALUES ('r1', 'POST', '/v1/messages');
	`); err != nil {
		t.Fatalf("setup legacy schema: %v", err)
	}
	legacyMgr := &Manager{db: legacyDB, dialect: database.DialectSQLite, broadcaster: NewBroadcaster()}
	archiveDB := newSQLiteArchiveBackingDB(t)
	attachTestArchiveDB(legacyMgr, archiveDB, ArchiveSelector{APIKeyIDs: []int64{1}}, nil)
	if err := legacyMgr.RunArchivePass(context.Background()); err == nil {
		t.Fatalf("expected fail-closed error when Primary lacks 034-037 columns")
	}
	if got := legacyMgr.GetArchiveWorkerStatus(context.Background()).ArchiveLastErrorCategory; got != ArchiveErrSchemaInvalid {
		t.Fatalf("expected %s, got %q", ArchiveErrSchemaInvalid, got)
	}

	// 2. NULL vs empty byte slice preservation across transfer.
	m := newArchiveTestManager(t)
	key := int64(11)
	if err := m.Add(&RequestLog{
		ID:          "req_null_vs_empty",
		Status:      StatusCompleted,
		InitialTime: time.Now().UTC(),
		Type:        "claude",
		Model:       "claude-sonnet-4",
		Endpoint:    "/v1/messages",
		APIKeyID:    &key,
	}); err != nil {
		t.Fatalf("Add: %v", err)
	}
	if _, err := m.db.Exec(`
		INSERT INTO request_debug_logs (
			request_id, request_method, request_path,
			request_headers, request_removed_headers, request_modified_headers,
			request_body, request_body_size,
			response_status, response_headers, response_body, response_body_size,
			created_at, capture_seq, local_purge_seq
		) VALUES ('req_null_vs_empty', 'POST', '/v1/messages', NULL, X'', NULL, NULL, 0, 200, NULL, X'', 0, NULL, 1, 0)
	`); err != nil {
		t.Fatalf("insert null vs empty row: %v", err)
	}
	attachTestArchiveDB(m, archiveDB, ArchiveSelector{APIKeyIDs: []int64{key}}, nil)
	if err := m.RunArchivePass(context.Background()); err != nil {
		t.Fatalf("RunArchivePass null vs empty: %v", err)
	}
	var reqHeadersIsNull, removedIsNull, respBodyIsNull bool
	if err := archiveDB.QueryRow(`
		SELECT request_headers IS NULL, request_removed_headers IS NULL, response_body IS NULL
		FROM cc_archive.request_debug_logs
		WHERE request_id = 'req_null_vs_empty'
	`).Scan(&reqHeadersIsNull, &removedIsNull, &respBodyIsNull); err != nil {
		t.Fatalf("query nullability: %v", err)
	}
	if !reqHeadersIsNull {
		t.Fatalf("expected request_headers to remain NULL")
	}
	if removedIsNull || respBodyIsNull {
		t.Fatalf("expected empty blobs (X'') to remain non-NULL, got removedIsNull=%v respBodyIsNull=%v", removedIsNull, respBodyIsNull)
	}
}

func TestGetDebugLogContext_ErrorCategoriesAndNullableFields(t *testing.T) {
	m := newArchiveTestManager(t)
	archiveDB := newSQLiteArchiveBackingDB(t)

	if err := m.Add(&RequestLog{
		ID:          "req_unmarked",
		Status:      StatusCompleted,
		InitialTime: time.Now().UTC(),
		Type:        "claude",
		Model:       "claude-sonnet-4",
		Endpoint:    "/v1/messages",
	}); err != nil {
		t.Fatalf("Add unmarked: %v", err)
	}
	if err := m.Add(&RequestLog{
		ID:          "req_archived_missing",
		Status:      StatusCompleted,
		InitialTime: time.Now().UTC(),
		Type:        "claude",
		Model:       "claude-sonnet-4",
		Endpoint:    "/v1/messages",
	}); err != nil {
		t.Fatalf("Add archived missing: %v", err)
	}
	if err := m.Add(&RequestLog{
		ID:          "req_archived_nullable",
		Status:      StatusCompleted,
		InitialTime: time.Now().UTC(),
		Type:        "claude",
		Model:       "claude-sonnet-4",
		Endpoint:    "/v1/messages",
	}); err != nil {
		t.Fatalf("Add archived nullable: %v", err)
	}
	if _, err := m.db.Exec(`UPDATE request_logs SET has_archived_debug = TRUE WHERE id IN ('req_archived_missing', 'req_archived_nullable')`); err != nil {
		t.Fatalf("mark archived: %v", err)
	}

	// Unmarked miss -> (nil, nil) (404).
	entry, err := m.GetDebugLogContext(context.Background(), "req_unmarked")
	if err != nil || entry != nil {
		t.Fatalf("unmarked miss got (%+v, %v), want (nil, nil)", entry, err)
	}

	// Marked archived but Archive unconfigured -> ErrArchiveUnavailable (503).
	if _, err := m.GetDebugLogContext(context.Background(), "req_archived_missing"); !errors.Is(err, ErrArchiveUnavailable) {
		t.Fatalf("unconfigured archive got %v, want ErrArchiveUnavailable", err)
	}

	// Attach archive DB -> missing row returns ErrArchiveIntegrity and NEVER clears has_archived_debug.
	attachTestArchiveDB(m, archiveDB, ArchiveSelector{}, nil)
	if _, err := m.GetDebugLogContext(context.Background(), "req_archived_missing"); !errors.Is(err, ErrArchiveIntegrity) {
		t.Fatalf("missing archive row got %v, want ErrArchiveIntegrity", err)
	}
	var stillMarked bool
	if err := m.db.QueryRow(`SELECT has_archived_debug FROM request_logs WHERE id = 'req_archived_missing'`).Scan(&stillMarked); err != nil || !stillMarked {
		t.Fatalf("has_archived_debug must never be cleared on integrity error: stillMarked=%v err=%v", stillMarked, err)
	}

	// Nullable created_at / request_body_size / response_status / response_body_size round-trip cleanly.
	compBody, _ := compressData([]byte(`{"ok":true}`))
	if _, err := archiveDB.Exec(`
		INSERT INTO cc_archive.request_debug_logs (
			request_id, request_method, request_path,
			request_headers, request_body, request_body_size,
			response_status, response_headers, response_body, response_body_size,
			created_at, capture_seq, local_purge_seq
		) VALUES (?, 'POST', '/v1/messages', NULL, ?, NULL, NULL, NULL, NULL, NULL, NULL, 1, 0)
	`, "req_archived_nullable", compBody); err != nil {
		t.Fatalf("insert nullable archive row: %v", err)
	}

	nullableEntry, err := m.GetDebugLogContext(context.Background(), "req_archived_nullable")
	if err != nil {
		t.Fatalf("GetDebugLogContext nullable: %v", err)
	}
	if nullableEntry == nil || nullableEntry.RequestBody != `{"ok":true}` || !nullableEntry.CreatedAt.IsZero() || nullableEntry.ResponseStatus != 0 {
		t.Fatalf("unexpected nullableEntry: %+v", nullableEntry)
	}
}

// --- Lightweight sql/driver stub to exercise validateArchiveDatabase (pg_catalog checks) ---

type stubPGConfig struct {
	pingErr              error
	hasPublicRequestLogs bool
	tableOID             int64 // 0 = missing
	hasFK                bool
	pkCols               []string
	columns              []archiveColumnSpec
}

type stubPGDriver struct {
	mu  sync.Mutex
	cfg *stubPGConfig
}

func (d *stubPGDriver) Open(name string) (driver.Conn, error) {
	return &stubPGConn{drv: d}, nil
}

type stubPGConn struct{ drv *stubPGDriver }

func (c *stubPGConn) Prepare(query string) (driver.Stmt, error) { return nil, nil }
func (c *stubPGConn) Close() error                              { return nil }
func (c *stubPGConn) Begin() (driver.Tx, error)                 { return nil, nil }
func (c *stubPGConn) Ping(ctx context.Context) error {
	c.drv.mu.Lock()
	defer c.drv.mu.Unlock()
	return c.drv.cfg.pingErr
}
func (c *stubPGConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.drv.mu.Lock()
	cfg := *c.drv.cfg
	c.drv.mu.Unlock()

	q := strings.ToLower(query)
	switch {
	case strings.Contains(q, "pg_catalog.version()"):
		return &stubRows{cols: []string{"version"}, rows: [][]driver.Value{{"PostgreSQL 16.4"}}}, nil
	case strings.Contains(q, "n.nspname = 'public'") && strings.Contains(q, "c.relname = 'request_logs'"):
		if !strings.Contains(q, "pg_catalog.pg_class") || strings.Contains(q, "information_schema") {
			return nil, fmt.Errorf("must use pg_catalog.pg_class, got %s", query)
		}
		return &stubRows{cols: []string{"exists"}, rows: [][]driver.Value{{cfg.hasPublicRequestLogs}}}, nil
	case strings.Contains(q, "n.nspname = 'cc_archive'") && strings.Contains(q, "c.relname = 'request_debug_logs'"):
		if cfg.tableOID == 0 {
			return &stubRows{cols: []string{"oid"}, rows: nil}, nil
		}
		return &stubRows{cols: []string{"oid"}, rows: [][]driver.Value{{cfg.tableOID}}}, nil
	case strings.Contains(q, "pg_catalog.pg_constraint") && strings.Contains(q, "contype = 'f'"):
		return &stubRows{cols: []string{"exists"}, rows: [][]driver.Value{{cfg.hasFK}}}, nil
	case strings.Contains(q, "pg_catalog.pg_constraint") && strings.Contains(q, "contype = 'p'"):
		var rows [][]driver.Value
		for _, pk := range cfg.pkCols {
			rows = append(rows, []driver.Value{pk})
		}
		return &stubRows{cols: []string{"cols"}, rows: rows}, nil
	case strings.Contains(q, "pg_catalog.pg_attribute"):
		var rows [][]driver.Value
		for _, col := range cfg.columns {
			rows = append(rows, []driver.Value{col.name, col.dataType, col.notNull})
		}
		return &stubRows{cols: []string{"attname", "format_type", "attnotnull"}, rows: rows}, nil
	default:
		return nil, fmt.Errorf("unexpected query: %s", query)
	}
}

type stubRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *stubRows) Columns() []string { return r.cols }
func (r *stubRows) Close() error      { return nil }
func (r *stubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

var (
	stubDriverOnce sync.Once
	stubDriverInst = &stubPGDriver{cfg: &stubPGConfig{}}
)

func TestValidateArchiveDatabase_FailClosedGuards(t *testing.T) {
	stubDriverOnce.Do(func() {
		sql.Register("stub_archive_pg", stubDriverInst)
	})
	db, err := sql.Open("stub_archive_pg", "")
	if err != nil {
		t.Fatalf("open stub db: %v", err)
	}
	defer db.Close()

	validCfg := func() stubPGConfig {
		cols := make([]archiveColumnSpec, len(expectedArchiveColumns))
		copy(cols, expectedArchiveColumns)
		return stubPGConfig{
			tableOID: 1001,
			pkCols:   []string{"request_id"},
			columns:  cols,
		}
	}

	cases := []struct {
		name     string
		mutate   func(*stubPGConfig)
		wantCat  string
		wantPass bool
	}{
		{
			name:     "valid archive schema",
			mutate:   func(c *stubPGConfig) {},
			wantPass: true,
		},
		{
			name:    "public.request_logs present (self-archive)",
			mutate:  func(c *stubPGConfig) { c.hasPublicRequestLogs = true },
			wantCat: ArchiveErrSelfTarget,
		},
		{
			name:    "foreign key present on cc_archive.request_debug_logs",
			mutate:  func(c *stubPGConfig) { c.hasFK = true },
			wantCat: ArchiveErrSelfTarget,
		},
		{
			name:    "cc_archive.request_debug_logs missing",
			mutate:  func(c *stubPGConfig) { c.tableOID = 0 },
			wantCat: ArchiveErrSchemaInvalid,
		},
		{
			name:    "wrong primary key",
			mutate:  func(c *stubPGConfig) { c.pkCols = []string{"request_id,capture_seq"} },
			wantCat: ArchiveErrSchemaInvalid,
		},
		{
			name:    "wrong nullability on created_at",
			mutate:  func(c *stubPGConfig) { c.columns[12].notNull = true },
			wantCat: ArchiveErrSchemaInvalid,
		},
		{
			name:    "unreachable ping error",
			mutate:  func(c *stubPGConfig) { c.pingErr = errors.New("connection refused") },
			wantCat: ArchiveErrUnreachable,
		},
		{
			name:    "timeout ping error",
			mutate:  func(c *stubPGConfig) { c.pingErr = context.DeadlineExceeded },
			wantCat: ArchiveErrTimeout,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validCfg()
			tc.mutate(&cfg)
			stubDriverInst.mu.Lock()
			stubDriverInst.cfg = &cfg
			stubDriverInst.mu.Unlock()

			err := validateArchiveDatabase(context.Background(), db)
			if tc.wantPass {
				if err != nil {
					t.Fatalf("expected pass, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error with category %s", tc.wantCat)
			}
			if got := categorizeArchiveError(err); got != tc.wantCat {
				t.Fatalf("category = %q, want %q (err=%v)", got, tc.wantCat, err)
			}
		})
	}
}

func TestArchivePostgreSQL_RealIntegration(t *testing.T) {
	primaryDSN := os.Getenv("CC_BRIDGE_TEST_POSTGRES_DSN")
	archiveDSN := os.Getenv("CC_BRIDGE_ARCHIVE_TEST_POSTGRES_URL")
	if primaryDSN == "" || archiveDSN == "" {
		t.Skip("set CC_BRIDGE_TEST_POSTGRES_DSN and CC_BRIDGE_ARCHIVE_TEST_POSTGRES_URL to run live PostgreSQL archive integration test")
	}

	ctx := context.Background()
	primaryDB, err := database.New(database.Config{Type: database.DialectPostgreSQL, URL: primaryDSN})
	if err != nil {
		t.Fatalf("connect primary PG: %v", err)
	}
	t.Cleanup(func() {
		_ = primaryDB.Close()
	})

	if err := database.RunMigrations(primaryDB); err != nil {
		t.Fatalf("primary RunMigrations: %v", err)
	}

	archivePool, err := openArchivePool(archiveDSN)
	if err != nil {
		t.Fatalf("open archive pool: %v", err)
	}
	t.Cleanup(func() {
		_ = archivePool.Close()
	})

	if _, err := archivePool.Exec(ArchiveSchemaDDL); err != nil {
		t.Fatalf("provision archive DDL: %v", err)
	}

	// Self-archive guard must reject Primary DSN as an Archive target.
	if err := validateArchiveDatabase(ctx, primaryDB.Raw()); categorizeArchiveError(err) != ArchiveErrSelfTarget {
		t.Fatalf("expected ArchiveErrSelfTarget on Primary DB, got %v", err)
	}

	// Verify restricted-role pg_catalog.pg_class self-archive guard when DB permissions allow role creation.
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	restrictedPrimaryRole := "cc_archive_restricted_pri_" + suffix
	if restrictedPrimaryDSN, cleanupRole := tryCreateRestrictedPGDSN(t, primaryDB.Raw(), primaryDSN, restrictedPrimaryRole, false); restrictedPrimaryDSN != "" {
		defer cleanupRole()
		restrictedPool, err := openArchivePool(restrictedPrimaryDSN)
		if err != nil {
			t.Fatalf("open restricted primary pool: %v", err)
		}
		defer func() { _ = restrictedPool.Close() }()
		if err := validateArchiveDatabase(ctx, restrictedPool); categorizeArchiveError(err) != ArchiveErrSelfTarget {
			t.Fatalf("restricted role without public.request_logs privileges must still fail with ArchiveErrSelfTarget via pg_catalog.pg_class, got %v", err)
		}
	}

	if err := validateArchiveDatabase(ctx, archivePool); err != nil {
		t.Fatalf("validateArchiveDatabase on real Archive PG: %v", err)
	}

	// Optionally use a restricted Archive runtime role (USAGE + SELECT/INSERT/UPDATE only, NO DELETE).
	runtimeArchiveDSN := archiveDSN
	restrictedArchiveRole := "cc_archive_restricted_arc_" + suffix
	if dsn, cleanupRole := tryCreateRestrictedPGDSN(t, archivePool, archiveDSN, restrictedArchiveRole, true); dsn != "" {
		defer cleanupRole()
		runtimeArchiveDSN = dsn
	}

	mgr, err := NewManagerWithDB(primaryDB, "")
	if err != nil {
		t.Fatalf("NewManagerWithDB PG: %v", err)
	}
	t.Cleanup(func() {
		mgr.CloseArchive(context.Background())
		_ = mgr.Close()
	})

	targetKey := int64(9001001 + time.Now().UnixNano()%100000)
	nonTargetKey := targetKey + 1
	masterKey := int64(0)

	targetReqID := "pg_int_target_" + suffix
	nullableReqID := "pg_int_nullable_" + suffix
	masterReqID := "pg_int_master_" + suffix
	fwdReqID := "pg_int_fwd_" + suffix
	nonTargetReqID := "pg_int_nontarget_" + suffix
	conflictReqID := "pg_int_conflict_" + suffix

	cleanupIDs := []string{targetReqID, nullableReqID, masterReqID, fwdReqID, nonTargetReqID, conflictReqID}
	t.Cleanup(func() {
		for _, id := range cleanupIDs {
			_, _ = archivePool.Exec(`DELETE FROM cc_archive.request_debug_logs WHERE request_id = $1`, id)
			_, _ = primaryDB.Raw().Exec(`DELETE FROM request_debug_logs WHERE request_id = $1`, id)
			_, _ = primaryDB.Raw().Exec(`DELETE FROM request_logs WHERE id = $1`, id)
		}
	})

	now := time.Now().UTC().Truncate(time.Microsecond)
	addParent := func(id string, keyID *int64) {
		if err := mgr.Add(&RequestLog{
			ID:          id,
			Status:      StatusCompleted,
			InitialTime: now,
			Type:        "claude",
			Model:       "claude-sonnet-4",
			Endpoint:    "/v1/messages",
			APIKeyID:    keyID,
		}); err != nil {
			t.Fatalf("Add parent %s: %v", id, err)
		}
	}
	addParent(targetReqID, &targetKey)
	addParent(nullableReqID, &targetKey)
	addParent(masterReqID, &masterKey)
	addParent(fwdReqID, nil)
	addParent(nonTargetReqID, &nonTargetKey)

	if err := mgr.AddDebugLog(&DebugLogEntry{
		RequestID:              targetReqID,
		RequestMethod:          httpMethodPost,
		RequestPath:            "/v1/messages",
		RequestHeaders:         map[string]string{"Authorization": "Bearer secret"},
		RequestRemovedHeaders:  map[string]string{"X-Remove": "1"},
		RequestModifiedHeaders: map[string]string{"X-Mod": "2"},
		RequestBody:            `{"hello":"pg-archive"}`,
		RequestBodySize:        22,
		ResponseStatus:         200,
		ResponseHeaders:        map[string]string{"Content-Type": "application/json", "Set-Cookie": "pg-cookie"},
		ResponseBody:           `{"ok":true}`,
		ResponseBodySize:       11,
		CreatedAt:              now,
	}); err != nil {
		t.Fatalf("AddDebugLog target: %v", err)
	}

	// Row with nullable fields + empty body bytes vs NULL headers.
	if err := mgr.AddDebugLog(&DebugLogEntry{
		RequestID:      nullableReqID,
		RequestMethod:  httpMethodPost,
		RequestPath:    "/v1/messages",
		ResponseStatus: 204,
		CreatedAt:      now,
	}); err != nil {
		t.Fatalf("AddDebugLog nullable: %v", err)
	}
	// Null out response_headers while keeping request_body as empty compressed/non-null bytea (`\x`) directly
	// to verify NULL vs empty bytea distinction in real PG->PG round-trip.
	if _, err := primaryDB.Raw().Exec(
		`UPDATE request_debug_logs SET request_body = '\x'::bytea, response_headers = NULL, response_status = NULL, created_at = NULL WHERE request_id = $1`,
		nullableReqID,
	); err != nil {
		t.Fatalf("prepare nullable PG row: %v", err)
	}

	for _, id := range []string{masterReqID, fwdReqID, nonTargetReqID} {
		if err := mgr.AddDebugLog(&DebugLogEntry{
			RequestID:      id,
			RequestMethod:  httpMethodPost,
			RequestPath:    "/v1/messages",
			RequestBody:    "body-" + id,
			ResponseStatus: 200,
			ResponseBody:   "resp-" + id,
			CreatedAt:      now,
		}); err != nil {
			t.Fatalf("AddDebugLog %s: %v", id, err)
		}
	}

	var targetCreatedAt time.Time
	if err := primaryDB.Raw().QueryRow(`SELECT created_at FROM request_debug_logs WHERE request_id = $1`, targetReqID).Scan(&targetCreatedAt); err != nil {
		t.Fatalf("read primary created_at for %s: %v", targetReqID, err)
	}

	mgr.ConfigureArchive(ArchiveConfig{
		DatabaseURL:         runtimeArchiveDSN,
		Interval:            time.Minute,
		BatchSize:           10,
		MaxBatchesPerPass:   10,
		PassByteBudgetBytes: 64 * 1024 * 1024,
		SelectorProvider: func() ArchiveSelector {
			return ArchiveSelector{APIKeyIDs: []int64{targetKey, masterKey}}
		},
	})

	if err := mgr.RunArchivePass(ctx); err != nil {
		t.Fatalf("RunArchivePass PG: %v", err)
	}

	// Verify target rows + master key row were deleted from Primary and marked has_archived_debug=TRUE,
	// while forward-proxy NULL key and non-target rows remained on Primary.
	for _, tc := range []struct {
		id         string
		wantLocal  bool
		wantMarked bool
	}{
		{targetReqID, false, true},
		{nullableReqID, false, true},
		{masterReqID, false, true},
		{fwdReqID, true, false},
		{nonTargetReqID, true, false},
	} {
		var marked bool
		if err := primaryDB.Raw().QueryRow(`SELECT has_archived_debug FROM request_logs WHERE id = $1`, tc.id).Scan(&marked); err != nil {
			t.Fatalf("query primary %s: %v", tc.id, err)
		}
		if marked != tc.wantMarked {
			t.Fatalf("%s has_archived_debug=%v, want %v", tc.id, marked, tc.wantMarked)
		}
		var localCnt int
		if err := primaryDB.Raw().QueryRow(`SELECT COUNT(*) FROM request_debug_logs WHERE request_id = $1`, tc.id).Scan(&localCnt); err != nil {
			t.Fatalf("count primary debug %s: %v", tc.id, err)
		}
		if (localCnt > 0) != tc.wantLocal {
			t.Fatalf("%s local debug count=%d, wantLocal=%v", tc.id, localCnt, tc.wantLocal)
		}
	}

	// Independently verify raw compressed bytes, nullable bytea vs NULL, and timestamp in real Archive PG.
	var rawTargetBody []byte
	if err := archivePool.QueryRow(`SELECT request_body FROM cc_archive.request_debug_logs WHERE request_id = $1`, targetReqID).Scan(&rawTargetBody); err != nil {
		t.Fatalf("query archive target raw request_body: %v", err)
	}
	if wantRaw := gzipCompressForArchiveTest(t, []byte(`{"hello":"pg-archive"}`)); !bytes.Equal(rawTargetBody, wantRaw) {
		t.Fatalf("raw PG request_body gzip bytes mismatch: got %d bytes, want %d bytes", len(rawTargetBody), len(wantRaw))
	}

	var (
		gotReqBody  nullableBytes
		gotRespHdr  nullableBytes
		gotCreated  nullableTimestamp
		gotCapture  int64
		gotPurgeSeq int64
	)
	if err := archivePool.QueryRow(
		`SELECT request_body, response_headers, created_at, capture_seq, local_purge_seq FROM cc_archive.request_debug_logs WHERE request_id = $1`,
		nullableReqID,
	).Scan(&gotReqBody, &gotRespHdr, &gotCreated, &gotCapture, &gotPurgeSeq); err != nil {
		t.Fatalf("query archive nullable row: %v", err)
	}
	if !gotReqBody.Valid || len(gotReqBody.Data) != 0 || gotRespHdr.Valid || gotCreated.Valid || gotCapture <= 0 || gotPurgeSeq != 0 {
		t.Fatalf("unexpected PG nullable archive row: reqBody=(valid=%v,len=%d) respHdr.valid=%v created.valid=%v cap=%d purge=%d",
			gotReqBody.Valid, len(gotReqBody.Data), gotRespHdr.Valid, gotCreated.Valid, gotCapture, gotPurgeSeq)
	}

	// Verify local GetDebugLog returns nil while authorized GetDebugLogContext falls back to Archive PG.
	if localEntry, err := mgr.GetDebugLog(targetReqID); err != nil || localEntry != nil {
		t.Fatalf("expected nil local GetDebugLog after archive, got (%+v, %v)", localEntry, err)
	}
	archivedEntry, err := mgr.GetDebugLogContext(ctx, targetReqID)
	if err != nil || archivedEntry == nil {
		t.Fatalf("GetDebugLogContext target PG failed: (%+v, %v)", archivedEntry, err)
	}
	if archivedEntry.RequestBody != `{"hello":"pg-archive"}` || archivedEntry.ResponseBody != `{"ok":true}` ||
		archivedEntry.RequestHeadersRaw["Authorization"] != "Bearer secret" || !archivedEntry.CreatedAt.Equal(targetCreatedAt) {
		t.Fatalf("unexpected GetDebugLogContext decoded PG payload: %+v (want CreatedAt=%v)", archivedEntry, targetCreatedAt)
	}

	// Verify 3-disjunct conflict SQL winner matrix directly on real Archive PG.
	insertWinnerCase := func(body string, capSeq, purgeSeq int64) {
		_, err := archivePool.Exec(archiveUpsertSQL,
			conflictReqID, "POST", "/v1/messages",
			nil, nil, nil, []byte(body), len(body),
			200, nil, []byte("resp"), 4,
			now, capSeq, purgeSeq,
		)
		if err != nil {
			t.Fatalf("archiveUpsertSQL(%s,%d,%d): %v", body, capSeq, purgeSeq, err)
		}
	}
	insertWinnerCase("c2p1", 2, 1)
	insertWinnerCase("c1p0-wins-over-c2p1", 1, 0)
	var winnerBody []byte
	var winnerCap, winnerPurge int64
	if err := archivePool.QueryRow(`SELECT request_body, capture_seq, local_purge_seq FROM cc_archive.request_debug_logs WHERE request_id = $1`, conflictReqID).
		Scan(&winnerBody, &winnerCap, &winnerPurge); err != nil {
		t.Fatalf("scan conflict winner: %v", err)
	}
	if string(winnerBody) != "c1p0-wins-over-c2p1" || winnerCap != 1 || winnerPurge != 0 {
		t.Fatalf("(2,1)->(1,0) wrong winner: body=%q cap=%d purge=%d", string(winnerBody), winnerCap, winnerPurge)
	}
	_, _ = archivePool.Exec(`DELETE FROM cc_archive.request_debug_logs WHERE request_id = $1`, conflictReqID)
	insertWinnerCase("c1p1", 1, 1)
	insertWinnerCase("c1p0-wins", 1, 0)
	insertWinnerCase("c2p0-wins", 2, 0)
	if err := archivePool.QueryRow(`SELECT request_body, capture_seq, local_purge_seq FROM cc_archive.request_debug_logs WHERE request_id = $1`, conflictReqID).
		Scan(&winnerBody, &winnerCap, &winnerPurge); err != nil {
		t.Fatalf("scan conflict winner 2: %v", err)
	}
	if string(winnerBody) != "c2p0-wins" || winnerCap != 2 || winnerPurge != 0 {
		t.Fatalf("(1,1)->(1,0)->(2,0) wrong winner: body=%q cap=%d purge=%d", string(winnerBody), winnerCap, winnerPurge)
	}
}

const httpMethodPost = "POST"

func tryCreateRestrictedPGDSN(t *testing.T, adminDB *sql.DB, baseDSN, roleName string, archiveGrants bool) (string, func()) {
	t.Helper()
	parsed, err := url.Parse(baseDSN)
	if err != nil {
		return "", nil
	}
	pass := "cc_restricted_pw_123!"
	if _, err := adminDB.Exec(fmt.Sprintf(`CREATE ROLE %s LOGIN PASSWORD '%s'`, roleName, pass)); err != nil {
		t.Logf("skipping restricted PG role check (%s): %v", roleName, err)
		return "", nil
	}
	cleanup := func() {
		_, _ = adminDB.Exec(fmt.Sprintf(`REVOKE ALL ON SCHEMA cc_archive FROM %s`, roleName))
		_, _ = adminDB.Exec(fmt.Sprintf(`REVOKE ALL ON ALL TABLES IN SCHEMA cc_archive FROM %s`, roleName))
		_, _ = adminDB.Exec(fmt.Sprintf(`REVOKE ALL ON ALL TABLES IN SCHEMA public FROM %s`, roleName))
		_, _ = adminDB.Exec(fmt.Sprintf(`DROP ROLE IF EXISTS %s`, roleName))
	}
	if archiveGrants {
		if _, err := adminDB.Exec(fmt.Sprintf(`GRANT USAGE ON SCHEMA cc_archive TO %s`, roleName)); err != nil {
			cleanup()
			return "", nil
		}
		if _, err := adminDB.Exec(fmt.Sprintf(`GRANT SELECT, INSERT, UPDATE ON TABLE cc_archive.request_debug_logs TO %s`, roleName)); err != nil {
			cleanup()
			return "", nil
		}
	} else {
		_, _ = adminDB.Exec(fmt.Sprintf(`REVOKE ALL ON TABLE public.request_logs FROM %s`, roleName))
	}
	parsed.User = url.UserPassword(roleName, pass)
	return parsed.String(), cleanup
}

// =============================================================================
// Review findings 1, 2, 3: Primary deadlines, fault injection, inventory failure
// =============================================================================

func TestArchivePrimaryGateAndResolver_DeadlinesAndCancellation(t *testing.T) {
	// 1. Primary schema gate respects caller deadline/cancellation when Primary connection pool is blocked.
	m := newArchiveTestManager(t)
	m.db.SetMaxOpenConns(1)
	heldConn, err := m.db.Conn(context.Background())
	if err != nil {
		t.Fatalf("acquire sole primary conn: %v", err)
	}
	defer func() { _ = heldConn.Close() }()

	state := m.ensureArchiveState()
	timeoutCtx, cancelTimeout := context.WithTimeout(context.Background(), 35*time.Millisecond)
	defer cancelTimeout()
	start := time.Now()
	err = m.ensurePrimaryArchiveColumns(timeoutCtx, state)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("ensurePrimaryArchiveColumns blocked too long: %v", elapsed)
	}
	if categorizeArchiveError(err) != ArchiveErrTimeout {
		t.Fatalf("expected ArchiveErrTimeout on blocked Primary schema gate, got %v (cat=%s)", err, categorizeArchiveError(err))
	}

	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if err := m.ensurePrimaryArchiveColumns(canceledCtx, state); categorizeArchiveError(err) != ArchiveErrTimeout {
		t.Fatalf("expected ArchiveErrTimeout on canceled context, got %v", err)
	}

	// 2. Configured UserKeyResolver receives bounded deadline and unblocks on shutdown cancellation.
	releaseResolver := make(chan struct{})
	defer close(releaseResolver)
	var observedDeadline bool
	parentCtx, cancelParent := context.WithCancel(context.Background())
	go func() {
		time.Sleep(35 * time.Millisecond)
		cancelParent()
	}()
	start = time.Now()
	_, err = m.resolveArchiveTargetKeyIDs(parentCtx, ArchiveConfig{
		SelectorProvider: func() ArchiveSelector {
			return ArchiveSelector{UserIDs: []string{"u-blocked"}}
		},
		UserKeyResolver: func(ctx context.Context, userIDs []string) ([]int64, error) {
			_, observedDeadline = ctx.Deadline()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-releaseResolver:
				return nil, nil
			}
		},
	})
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("resolveArchiveTargetKeyIDs ignored shutdown cancellation: %v", elapsed)
	}
	if !observedDeadline {
		t.Fatalf("expected UserKeyResolver context to have a bounded deadline")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from blocked UserKeyResolver, got %v", err)
	}
}

func TestGetArchiveWorkerStatus_SurfacesInventoryLookupErrors(t *testing.T) {
	t.Run("selector resolver failure surfaces safe error without zero count", func(t *testing.T) {
		m := newArchiveTestManager(t)
		archiveDB := newSQLiteArchiveBackingDB(t)
		attachTestArchiveDB(m, archiveDB, ArchiveSelector{UserIDs: []string{"u-1"}}, func(ctx context.Context, userIDs []string) ([]int64, error) {
			return nil, errors.New("secret-postgres-user-pass-leak")
		})

		status := m.GetArchiveWorkerStatus(context.Background())
		if status.ArchivePendingCount != nil || status.ArchiveOldestPendingAt != nil {
			t.Fatalf("expected nil inventory count & timestamp on resolver error, got count=%v oldest=%v", status.ArchivePendingCount, status.ArchiveOldestPendingAt)
		}
		if status.ArchiveInventoryError != ArchiveErrInventoryFailed {
			t.Fatalf("ArchiveInventoryError = %q, want %q", status.ArchiveInventoryError, ArchiveErrInventoryFailed)
		}
		if strings.Contains(status.ArchiveInventoryError, "secret") {
			t.Fatalf("inventory error leaked raw error details: %q", status.ArchiveInventoryError)
		}
	})

	t.Run("selector timeout surfaces timeout category", func(t *testing.T) {
		m := newArchiveTestManager(t)
		archiveDB := newSQLiteArchiveBackingDB(t)
		attachTestArchiveDB(m, archiveDB, ArchiveSelector{UserIDs: []string{"u-1"}}, func(ctx context.Context, userIDs []string) ([]int64, error) {
			return nil, context.DeadlineExceeded
		})

		status := m.GetArchiveWorkerStatus(context.Background())
		if status.ArchivePendingCount != nil {
			t.Fatalf("expected nil pending count on timeout, got %d", *status.ArchivePendingCount)
		}
		if status.ArchiveInventoryError != ArchiveErrInventoryTimeout {
			t.Fatalf("ArchiveInventoryError = %q, want %q", status.ArchiveInventoryError, ArchiveErrInventoryTimeout)
		}
	})

	t.Run("primary inventory query failure surfaces safe error instead of zero", func(t *testing.T) {
		m := newArchiveTestManager(t)
		archiveDB := newSQLiteArchiveBackingDB(t)
		attachTestArchiveDB(m, archiveDB, ArchiveSelector{APIKeyIDs: []int64{42}}, nil)

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		status := m.GetArchiveWorkerStatus(canceledCtx)
		if status.ArchivePendingCount != nil || status.ArchiveOldestPendingAt != nil {
			t.Fatalf("expected nil pending count/timestamp on canceled inventory query, got %+v", status)
		}
		if status.ArchiveInventoryError != ArchiveErrInventoryTimeout {
			t.Fatalf("ArchiveInventoryError = %q, want %q", status.ArchiveInventoryError, ArchiveErrInventoryTimeout)
		}
	})
}

type faultArchiveController struct {
	mu           sync.Mutex
	mode         string // "", "rollback_fail", "uncertain_ack"
	commitCalls  int
	injectedErr  error
	sqliteDriver driver.Driver
	ccArchiveDSN string
}

var (
	faultArchiveDriverOnce sync.Once
	faultArchiveRegistryMu sync.Mutex
	faultArchiveCtrls      = map[string]*faultArchiveController{}
)

type faultArchiveDriver struct{}

func (d *faultArchiveDriver) Open(name string) (driver.Conn, error) {
	faultArchiveRegistryMu.Lock()
	ctrl := faultArchiveCtrls[name]
	faultArchiveRegistryMu.Unlock()
	if ctrl == nil {
		return nil, fmt.Errorf("unknown fault controller %s", name)
	}
	mainDSN, _, _ := strings.Cut(name, "|")
	inner, err := ctrl.sqliteDriver.Open(mainDSN)
	if err != nil {
		return nil, err
	}
	if _, err := inner.(driver.ExecerContext).ExecContext(
		context.Background(),
		fmt.Sprintf("ATTACH DATABASE '%s' AS cc_archive", strings.ReplaceAll(ctrl.ccArchiveDSN, "'", "''")),
		nil,
	); err != nil {
		_ = inner.Close()
		return nil, err
	}
	return &faultArchiveConn{inner: inner, ctrl: ctrl}, nil
}

type faultArchiveConn struct {
	inner driver.Conn
	ctrl  *faultArchiveController
}

func (c *faultArchiveConn) Prepare(query string) (driver.Stmt, error) {
	return c.inner.Prepare(query)
}

func (c *faultArchiveConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	if p, ok := c.inner.(driver.ConnPrepareContext); ok {
		return p.PrepareContext(ctx, query)
	}
	return c.inner.Prepare(query)
}

func (c *faultArchiveConn) Close() error { return c.inner.Close() }

func (c *faultArchiveConn) Begin() (driver.Tx, error) {
	tx, err := c.inner.Begin()
	if err != nil {
		return nil, err
	}
	return &faultArchiveTx{inner: tx, ctrl: c.ctrl}, nil
}

func (c *faultArchiveConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	bt, ok := c.inner.(driver.ConnBeginTx)
	if !ok {
		return c.Begin()
	}
	tx, err := bt.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &faultArchiveTx{inner: tx, ctrl: c.ctrl}, nil
}

func (c *faultArchiveConn) Ping(ctx context.Context) error {
	if p, ok := c.inner.(driver.Pinger); ok {
		return p.Ping(ctx)
	}
	return nil
}

type faultArchiveTx struct {
	inner driver.Tx
	ctrl  *faultArchiveController
}

func (tx *faultArchiveTx) Commit() error {
	tx.ctrl.mu.Lock()
	tx.ctrl.commitCalls++
	mode := tx.ctrl.mode
	errInjected := tx.ctrl.injectedErr
	tx.ctrl.mode = ""
	tx.ctrl.mu.Unlock()

	switch mode {
	case "rollback_fail":
		_ = tx.inner.Rollback()
		return errInjected
	case "uncertain_ack":
		if err := tx.inner.Commit(); err != nil {
			return err
		}
		return errInjected
	default:
		return tx.inner.Commit()
	}
}

func (tx *faultArchiveTx) Rollback() error {
	return tx.inner.Rollback()
}

func newFaultInjectableArchiveDB(t *testing.T) (*sql.DB, *faultArchiveController) {
	t.Helper()
	faultArchiveDriverOnce.Do(func() {
		sql.Register("fault_archive_sqlite", &faultArchiveDriver{})
	})
	baseSQLite, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open base sqlite: %v", err)
	}
	drv := baseSQLite.Driver()
	_ = baseSQLite.Close()

	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.db")
	ccArchivePath := filepath.Join(dir, "cc_archive.db")
	key := fmt.Sprintf("%s|%d", mainPath, time.Now().UnixNano())
	ctrl := &faultArchiveController{
		sqliteDriver: drv,
		ccArchiveDSN: ccArchivePath,
		injectedErr:  errors.New("injected commit ack lost"),
	}
	faultArchiveRegistryMu.Lock()
	faultArchiveCtrls[key] = ctrl
	faultArchiveRegistryMu.Unlock()
	t.Cleanup(func() {
		faultArchiveRegistryMu.Lock()
		delete(faultArchiveCtrls, key)
		faultArchiveRegistryMu.Unlock()
	})

	db, err := sql.Open("fault_archive_sqlite", key)
	if err != nil {
		t.Fatalf("open fault archive db: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	ddl := `
	CREATE TABLE cc_archive.request_debug_logs (
		request_id TEXT PRIMARY KEY,
		request_method TEXT NOT NULL,
		request_path TEXT NOT NULL,
		request_headers BLOB,
		request_removed_headers BLOB,
		request_modified_headers BLOB,
		request_body BLOB,
		request_body_size INTEGER,
		response_status INTEGER,
		response_headers BLOB,
		response_headers_raw BLOB,
		response_body BLOB,
		response_body_size INTEGER,
		created_at DATETIME,
		capture_seq BIGINT NOT NULL,
		local_purge_seq BIGINT NOT NULL DEFAULT 0
	);`
	if _, err := db.Exec(ddl); err != nil {
		t.Fatalf("create cc_archive table: %v", err)
	}
	return db, ctrl
}

func TestArchiveWorker_FaultInjectionPaths(t *testing.T) {
	ctx := context.Background()
	key := int64(505)

	seedTwoTargetRows := func(t *testing.T, m *Manager, prefix string) {
		t.Helper()
		for i := 1; i <= 2; i++ {
			id := fmt.Sprintf("%s_%d", prefix, i)
			if err := m.Add(&RequestLog{
				ID:          id,
				Status:      StatusCompleted,
				InitialTime: time.Now().UTC(),
				Type:        "claude",
				Model:       "claude-sonnet-4",
				Endpoint:    "/v1/messages",
				APIKeyID:    &key,
			}); err != nil {
				t.Fatalf("Add %s: %v", id, err)
			}
			if err := m.AddDebugLog(&DebugLogEntry{
				RequestID:      id,
				RequestMethod:  "POST",
				RequestPath:    "/v1/messages",
				RequestBody:    "payload-" + id,
				ResponseStatus: 200,
				ResponseBody:   "resp-" + id,
				CreatedAt:      time.Now().UTC(),
			}); err != nil {
				t.Fatalf("AddDebugLog %s: %v", id, err)
			}
		}
	}

	assertPrimaryIntact := func(t *testing.T, m *Manager, prefix string) {
		t.Helper()
		cnt, err := m.GetDebugLogCount()
		if err != nil || cnt != 2 {
			t.Fatalf("expected 2 local debug logs preserved, got (%d, %v)", cnt, err)
		}
		for i := 1; i <= 2; i++ {
			var marked bool
			if err := m.db.QueryRow(`SELECT has_archived_debug FROM request_logs WHERE id = ?`, fmt.Sprintf("%s_%d", prefix, i)).Scan(&marked); err != nil {
				t.Fatalf("query has_archived_debug: %v", err)
			}
			if marked {
				t.Fatalf("parent %s_%d must NOT be marked has_archived_debug before commit+finalize succeeds", prefix, i)
			}
		}
	}

	assertBothArchivedCleanly := func(t *testing.T, m *Manager, archiveDB *sql.DB, prefix string) {
		t.Helper()
		if cnt, err := m.GetDebugLogCount(); err != nil || cnt != 0 {
			t.Fatalf("expected 0 local debug logs after recovery pass, got (%d, %v)", cnt, err)
		}
		var arcCount int
		if err := archiveDB.QueryRow(`SELECT COUNT(*) FROM cc_archive.request_debug_logs WHERE request_id LIKE ?`, prefix+"_%").Scan(&arcCount); err != nil {
			t.Fatalf("count archive rows: %v", err)
		}
		if arcCount != 2 {
			t.Fatalf("expected 2 rows in archive after recovery pass, got %d", arcCount)
		}
		for i := 1; i <= 2; i++ {
			id := fmt.Sprintf("%s_%d", prefix, i)
			var marked bool
			if err := m.db.QueryRow(`SELECT has_archived_debug FROM request_logs WHERE id = ?`, id).Scan(&marked); err != nil {
				t.Fatalf("query parent %s: %v", id, err)
			}
			if !marked {
				t.Fatalf("expected %s has_archived_debug=TRUE after recovery pass", id)
			}
			got, err := m.GetDebugLogContext(ctx, id)
			if err != nil || got == nil || got.RequestBody != "payload-"+id {
				t.Fatalf("expected Archive fallback read for %s, got (%+v, %v)", id, got, err)
			}
		}
	}

	t.Run("mid-batch insert error rolls back archive batch and leaves primary untouched", func(t *testing.T) {
		m := newArchiveTestManager(t)
		archiveDB, _ := newFaultInjectableArchiveDB(t)
		attachTestArchiveDB(m, archiveDB, ArchiveSelector{APIKeyIDs: []int64{key}}, nil)
		seedTwoTargetRows(t, m, "fault_mid")

		if _, err := archiveDB.Exec(`
			CREATE TRIGGER cc_archive.fail_second_insert
			BEFORE INSERT ON request_debug_logs
			WHEN NEW.request_id = 'fault_mid_2'
			BEGIN
				SELECT RAISE(ABORT, 'injected mid-batch failure');
			END;
		`); err != nil {
			t.Fatalf("create trigger: %v", err)
		}

		if err := m.RunArchivePass(ctx); err == nil || !strings.Contains(err.Error(), "injected mid-batch failure") {
			t.Fatalf("expected injected mid-batch failure, got %v", err)
		}
		var arcCount int
		if err := archiveDB.QueryRow(`SELECT COUNT(*) FROM cc_archive.request_debug_logs`).Scan(&arcCount); err != nil {
			t.Fatalf("count archive: %v", err)
		}
		if arcCount != 0 {
			t.Fatalf("expected archive batch rollback to leave 0 rows, got %d", arcCount)
		}
		assertPrimaryIntact(t, m, "fault_mid")

		if _, err := archiveDB.Exec(`DROP TRIGGER cc_archive.fail_second_insert`); err != nil {
			t.Fatalf("drop trigger: %v", err)
		}
		if err := m.RunArchivePass(ctx); err != nil {
			t.Fatalf("recovery RunArchivePass: %v", err)
		}
		assertBothArchivedCleanly(t, m, archiveDB, "fault_mid")
	})

	t.Run("archive commit rollback failure preserves primary and succeeds on retry", func(t *testing.T) {
		m := newArchiveTestManager(t)
		archiveDB, ctrl := newFaultInjectableArchiveDB(t)
		attachTestArchiveDB(m, archiveDB, ArchiveSelector{APIKeyIDs: []int64{key}}, nil)
		seedTwoTargetRows(t, m, "fault_commit")

		ctrl.mu.Lock()
		ctrl.mode = "rollback_fail"
		ctrl.mu.Unlock()

		if err := m.RunArchivePass(ctx); err == nil || !errors.Is(err, ctrl.injectedErr) {
			t.Fatalf("expected injected commit error, got %v", err)
		}
		assertPrimaryIntact(t, m, "fault_commit")

		if err := m.RunArchivePass(ctx); err != nil {
			t.Fatalf("retry RunArchivePass: %v", err)
		}
		assertBothArchivedCleanly(t, m, archiveDB, "fault_commit")
	})

	t.Run("uncertain archive commit ack retries idempotently without data loss", func(t *testing.T) {
		m := newArchiveTestManager(t)
		archiveDB, ctrl := newFaultInjectableArchiveDB(t)
		attachTestArchiveDB(m, archiveDB, ArchiveSelector{APIKeyIDs: []int64{key}}, nil)
		seedTwoTargetRows(t, m, "fault_ack")

		ctrl.mu.Lock()
		ctrl.mode = "uncertain_ack"
		ctrl.mu.Unlock()

		if err := m.RunArchivePass(ctx); err == nil || !errors.Is(err, ctrl.injectedErr) {
			t.Fatalf("expected uncertain commit ack error, got %v", err)
		}
		// Archive already committed server-side, while Primary MUST still be intact until finalization runs on retry.
		var arcCount int
		if err := archiveDB.QueryRow(`SELECT COUNT(*) FROM cc_archive.request_debug_logs`).Scan(&arcCount); err != nil {
			t.Fatalf("count archive after uncertain ack: %v", err)
		}
		if arcCount != 2 {
			t.Fatalf("expected 2 committed archive rows despite lost ack, got %d", arcCount)
		}
		assertPrimaryIntact(t, m, "fault_ack")

		if err := m.RunArchivePass(ctx); err != nil {
			t.Fatalf("retry after uncertain ack: %v", err)
		}
		assertBothArchivedCleanly(t, m, archiveDB, "fault_ack")
	})

	t.Run("primary finalization tx failure rolls back local updates and retries safely", func(t *testing.T) {
		m := newArchiveTestManager(t)
		archiveDB, _ := newFaultInjectableArchiveDB(t)
		attachTestArchiveDB(m, archiveDB, ArchiveSelector{APIKeyIDs: []int64{key}}, nil)
		seedTwoTargetRows(t, m, "fault_pri_tx")

		if _, err := m.db.Exec(`
			CREATE TRIGGER fail_primary_finalize
			BEFORE DELETE ON request_debug_logs
			WHEN OLD.request_id = 'fault_pri_tx_2'
			BEGIN
				SELECT RAISE(ABORT, 'injected primary finalize error');
			END;
		`); err != nil {
			t.Fatalf("create primary trigger: %v", err)
		}

		if err := m.RunArchivePass(ctx); err == nil || !strings.Contains(err.Error(), "injected primary finalize error") {
			t.Fatalf("expected primary finalize error, got %v", err)
		}
		// Both parent UPDATEs + row deletes inside finalizeArchiveBatch Tx must roll back together.
		assertPrimaryIntact(t, m, "fault_pri_tx")

		if _, err := m.db.Exec(`DROP TRIGGER fail_primary_finalize`); err != nil {
			t.Fatalf("drop primary trigger: %v", err)
		}
		if err := m.RunArchivePass(ctx); err != nil {
			t.Fatalf("retry after primary tx failure: %v", err)
		}
		assertBothArchivedCleanly(t, m, archiveDB, "fault_pri_tx")
	})
}

// Keep unused gzip/bytes helper reference compiled for PG byte verification helper if needed.
func gzipCompressForArchiveTest(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}
