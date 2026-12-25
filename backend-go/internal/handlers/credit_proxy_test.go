package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/credit"
	"github.com/JillVernus/cc-bridge/internal/database"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

func TestCreditProxyRouteAndRequestLogDebitIntegration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	fixture := newCreditProxyIntegrationFixture(t)

	userKey := fixture.createAPIKey(t, "normal-owned", false, fixture.user.ID)
	adminOwnedKey := fixture.createAPIKey(t, "admin-owned", false, fixture.admin.ID)
	router := newCreditProxyIntegrationRouter(fixture.envCfg, fixture.apiKeyManager, fixture.creditService)

	for _, path := range []string{"/v1/messages", "/v1beta/models", "/v1alpha/models"} {
		w := performCreditProxyIntegrationRequest(router, path, userKey.Key)
		if w.Code != http.StatusPaymentRequired {
			t.Fatalf("%s zero-credit status = %d, want %d; body=%s", path, w.Code, http.StatusPaymentRequired, w.Body.String())
		}
	}

	if _, _, err := fixture.creditService.GrantCredit(ctx, credit.GrantCreditCommand{
		ActorUserID:  fixture.admin.ID,
		TargetUserID: fixture.user.ID,
		TargetRole:   webauth.RoleUser,
		TargetStatus: webauth.UserStatusActive,
		Amount:       10,
		Remark:       "integration seed",
	}); err != nil {
		t.Fatalf("GrantCredit() error = %v", err)
	}

	w := performCreditProxyIntegrationRequest(router, "/v1/messages", userKey.Key)
	if w.Code != http.StatusOK {
		t.Fatalf("funded user status = %d, want %d; body=%s", w.Code, http.StatusOK, w.Body.String())
	}

	debitErrs := []error{}
	fixture.requestLogManager.SetCreditDebitRecorder(func(requestLogID string) {
		debitErrs = append(debitErrs, fixture.creditService.DebitRequestLog(ctx, requestLogID))
	})

	requestLogID := "req-credit-proxy-integration"
	if err := fixture.requestLogManager.Add(&requestlog.RequestLog{
		ID:          requestLogID,
		Status:      requestlog.StatusPending,
		InitialTime: time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC),
		Type:        "claude",
		Model:       "claude-sonnet-4",
		Stream:      true,
		Endpoint:    "/v1/messages",
		APIKeyID:    &userKey.ID,
	}); err != nil {
		t.Fatalf("requestLogManager.Add() error = %v", err)
	}

	completed := &requestlog.RequestLog{
		Status:        requestlog.StatusCompleted,
		CompleteTime:  time.Date(2026, 7, 5, 12, 0, 2, 0, time.UTC),
		DurationMs:    2000,
		Type:          "claude",
		ProviderName:  "messages-a",
		Model:         "claude-sonnet-4",
		ResponseModel: "claude-sonnet-4",
		Price:         1.50,
		HTTPStatus:    http.StatusOK,
		Stream:        true,
		Endpoint:      "/v1/messages",
	}
	if err := fixture.requestLogManager.Update(requestLogID, completed); err != nil {
		t.Fatalf("first requestLogManager.Update() error = %v", err)
	}
	if err := fixture.requestLogManager.Update(requestLogID, completed); err != nil {
		t.Fatalf("second requestLogManager.Update() error = %v", err)
	}
	for _, err := range debitErrs {
		if err != nil {
			t.Fatalf("credit debit recorder error = %v", err)
		}
	}

	account, err := fixture.creditService.GetAccount(ctx, fixture.user.ID, webauth.RoleUser)
	if err != nil {
		t.Fatalf("GetAccount() error = %v", err)
	}
	if account.Balance != 8.50 {
		t.Fatalf("balance after duplicate finalization = %.2f, want 8.50", account.Balance)
	}

	debits, total, err := fixture.creditService.ListTransactions(ctx, credit.TransactionFilter{
		UserID: fixture.user.ID,
		Type:   credit.TransactionTypeDebit,
	})
	if err != nil {
		t.Fatalf("ListTransactions() error = %v", err)
	}
	if total != 1 || len(debits) != 1 {
		t.Fatalf("debits total=%d len=%d, want one idempotent debit; debits=%+v", total, len(debits), debits)
	}
	if debits[0].Amount != 1.50 || debits[0].SourceRequestLogID != requestLogID {
		t.Fatalf("debit = %+v, want amount 1.50 from %s", debits[0], requestLogID)
	}

	w = performCreditProxyIntegrationRequest(router, "/v1/messages", adminOwnedKey.Key)
	if w.Code != http.StatusOK {
		t.Fatalf("admin-owned key status = %d, want %d; body=%s", w.Code, http.StatusOK, w.Body.String())
	}
}

type creditProxyIntegrationFixture struct {
	envCfg            *config.EnvConfig
	apiKeyManager     *apikey.Manager
	creditService     *credit.Service
	requestLogManager *requestlog.Manager
	admin             *webauth.User
	user              *webauth.User
	authService       *webauth.Service
}

func newCreditProxyIntegrationFixture(t *testing.T) *creditProxyIntegrationFixture {
	t.Helper()

	db, err := database.New(database.Config{
		Type: database.DialectSQLite,
		URL:  filepath.Join(t.TempDir(), "credit-proxy-integration.db"),
	})
	if err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Fatalf("close database: %v", err)
		}
	})
	if err := database.RunMigrations(db); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	authService := webauth.NewService(webauth.NewStore(db))
	admin, err := authService.CreateUser(context.Background(), "credit-admin", "strong-password", webauth.RoleAdmin)
	if err != nil {
		t.Fatalf("create admin user: %v", err)
	}
	user, err := authService.CreateUser(context.Background(), "credit-user", "strong-password", webauth.RoleUser)
	if err != nil {
		t.Fatalf("create normal user: %v", err)
	}

	apiKeyManager, err := apikey.NewManagerWithDB(db)
	if err != nil {
		t.Fatalf("new api key manager: %v", err)
	}
	creditService := credit.NewService(credit.NewStore(db), authService.GetUserByID)
	requestLogManager, err := requestlog.NewManagerWithDB(db, "")
	if err != nil {
		t.Fatalf("new request log manager: %v", err)
	}
	t.Cleanup(func() {
		if err := requestLogManager.Close(); err != nil {
			t.Fatalf("close request log manager: %v", err)
		}
	})

	return &creditProxyIntegrationFixture{
		envCfg:            &config.EnvConfig{ProxyAccessKey: "bootstrap-secret-key"},
		apiKeyManager:     apiKeyManager,
		creditService:     creditService,
		requestLogManager: requestLogManager,
		admin:             admin,
		user:              user,
		authService:       authService,
	}
}

func (f *creditProxyIntegrationFixture) createAPIKey(t *testing.T, name string, isAdmin bool, ownerUserID string) *apikey.CreateAPIKeyResponse {
	t.Helper()

	key, err := f.apiKeyManager.Create(&apikey.CreateAPIKeyRequest{
		Name:        name,
		IsAdmin:     isAdmin,
		OwnerUserID: ownerUserID,
	})
	if err != nil {
		t.Fatalf("create API key %q: %v", name, err)
	}
	return key
}

func newCreditProxyIntegrationRouter(envCfg *config.EnvConfig, apiKeyManager *apikey.Manager, creditService *credit.Service) *gin.Engine {
	r := gin.New()
	for _, groupPath := range []string{"/v1", "/v1beta", "/v1alpha"} {
		group := r.Group(groupPath)
		middleware.UseProxyAuthAndCreditMiddleware(group, envCfg, apiKeyManager, creditService)
		group.POST("/*path", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"ok": true})
		})
	}
	return r
}

func performCreditProxyIntegrationRequest(router *gin.Engine, path, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}
