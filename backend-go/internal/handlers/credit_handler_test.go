package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/credit"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

func TestCreditHandlerGrantRequiresAdminAndRemark(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	adminCookie, csrfToken, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+fixture.userID+"/credits", gin.H{
		"amount": 10,
		"remark": "monthly credit",
	}, adminCookie, csrfToken)
	if w.Code != http.StatusCreated {
		t.Fatalf("grant status = %d, body=%s", w.Code, w.Body.String())
	}

	var body struct {
		Account     credit.Account     `json:"account"`
		Transaction credit.Transaction `json:"transaction"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode grant response: %v", err)
	}
	if body.Account.UserID != fixture.userID || body.Account.Balance != 10 {
		t.Fatalf("unexpected account: %+v", body.Account)
	}
	if body.Transaction.Type != credit.TransactionTypeGrant || body.Transaction.Remark != "monthly credit" || body.Transaction.ActorUserID != fixture.adminID {
		t.Fatalf("unexpected grant transaction: %+v", body.Transaction)
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+fixture.userID+"/credits", gin.H{
		"amount": 5,
		"remark": " ",
	}, adminCookie, csrfToken)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("blank remark status = %d, want %d; body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}
}

func TestCreditHandlerNormalUserCannotGrant(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	userCookie, csrfToken, _ := loginViaHandler(t, fixture, "user", "user-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+fixture.userID+"/credits", gin.H{
		"amount": 10,
		"remark": "not allowed",
	}, userCookie, csrfToken)
	if w.Code != http.StatusForbidden {
		t.Fatalf("normal user grant status = %d, want %d; body=%s", w.Code, http.StatusForbidden, w.Body.String())
	}
}

func TestCreditHandlerGrantRejectsDisabledAndAdminTargets(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	adminCookie, csrfToken, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	if err := fixture.svc.DisableUser(context.Background(), fixture.adminID, fixture.userID); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+fixture.userID+"/credits", gin.H{
		"amount": 10,
		"remark": "disabled target",
	}, adminCookie, csrfToken)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("disabled target status = %d, want %d; body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+fixture.adminID+"/credits", gin.H{
		"amount": 10,
		"remark": "admin target",
	}, adminCookie, csrfToken)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("admin target status = %d, want %d; body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}
}

func TestCreditHandlerMeReturnsAccountAndRecentTransactions(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	mustGrantCreditForHandlerTest(t, fixture, fixture.userID, 10, "seed balance")
	userCookie, _, _ := loginViaHandler(t, fixture, "user", "user-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/credits/me", nil, userCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("credit me status = %d, body=%s", w.Code, w.Body.String())
	}

	var body struct {
		Account      credit.Account       `json:"account"`
		Transactions []credit.Transaction `json:"transactions"`
		Total        int64                `json:"total"`
		HasMore      bool                 `json:"hasMore"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode credit me response: %v", err)
	}
	if body.Account.UserID != fixture.userID || body.Account.Balance != 10 {
		t.Fatalf("unexpected account: %+v", body.Account)
	}
	if body.Total != 1 || len(body.Transactions) != 1 || body.HasMore {
		t.Fatalf("unexpected summary: total=%d len=%d hasMore=%v", body.Total, len(body.Transactions), body.HasMore)
	}
	assertGrantActorRedactedForUser(t, body.Transactions[0], "seed balance")
}

func TestCreditHandlerUserListsOnlyOwnTransactions(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	other, err := fixture.svc.CreateUser(context.Background(), "other-user", "other-password", webauth.RoleUser)
	if err != nil {
		t.Fatalf("create other user: %v", err)
	}
	mustGrantCreditForHandlerTest(t, fixture, fixture.userID, 10, "user grant")
	mustGrantCreditForHandlerTest(t, fixture, other.ID, 20, "other grant")
	userCookie, _, _ := loginViaHandler(t, fixture, "user", "user-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/credits/transactions", nil, userCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("list own transactions status = %d, body=%s", w.Code, w.Body.String())
	}

	transactions := decodeCreditTransactionsResponse(t, w.Body.Bytes())
	if len(transactions) != 1 {
		t.Fatalf("transactions len = %d, want 1: %+v", len(transactions), transactions)
	}
	if transactions[0].UserID != fixture.userID {
		t.Fatalf("listed transaction for user %s, want %s", transactions[0].UserID, fixture.userID)
	}
	assertGrantActorRedactedForUser(t, transactions[0], "user grant")

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/credits/transactions?userId="+other.ID, nil, userCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("list own transactions with userId override status = %d, body=%s", w.Code, w.Body.String())
	}

	transactions = decodeCreditTransactionsResponse(t, w.Body.Bytes())
	if len(transactions) != 1 {
		t.Fatalf("override transactions len = %d, want 1: %+v", len(transactions), transactions)
	}
	if transactions[0].UserID != fixture.userID {
		t.Fatalf("userId override listed transaction for user %s, want %s", transactions[0].UserID, fixture.userID)
	}
	assertGrantActorRedactedForUser(t, transactions[0], "user grant")
}

func TestCreditHandlerAdminListsAllTransactions(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	other, err := fixture.svc.CreateUser(context.Background(), "other-user", "other-password", webauth.RoleUser)
	if err != nil {
		t.Fatalf("create other user: %v", err)
	}
	mustGrantCreditForHandlerTest(t, fixture, fixture.userID, 10, "user grant")
	mustGrantCreditForHandlerTest(t, fixture, other.ID, 20, "other grant")
	adminCookie, _, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/credits/transactions", nil, adminCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin list transactions status = %d, body=%s", w.Code, w.Body.String())
	}

	transactions := decodeCreditTransactionsResponse(t, w.Body.Bytes())
	if len(transactions) != 2 {
		t.Fatalf("transactions len = %d, want 2: %+v", len(transactions), transactions)
	}
	if !hasCreditTransactionForUser(transactions, fixture.userID) || !hasCreditTransactionForUser(transactions, other.ID) {
		t.Fatalf("admin response missing transactions for expected users: %+v", transactions)
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/credits/transactions?userId="+fixture.userID, nil, adminCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin filtered list transactions status = %d, body=%s", w.Code, w.Body.String())
	}

	transactions = decodeCreditTransactionsResponse(t, w.Body.Bytes())
	if len(transactions) != 1 {
		t.Fatalf("filtered transactions len = %d, want 1: %+v", len(transactions), transactions)
	}
	if transactions[0].UserID != fixture.userID {
		t.Fatalf("filtered transaction user = %s, want %s", transactions[0].UserID, fixture.userID)
	}
}

func TestCreditHandlerListTransactionsIncludesEnrichedMetadata(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	mustGrantCreditForHandlerTest(t, fixture, fixture.userID, 10, "seed balance")
	seedRequestLogForCreditHandlerTest(t, fixture, "req-credit-1", 1.25, "gpt-5", "/v1/responses", "Codex")
	if _, _, err := fixture.credit.Debit(context.Background(), credit.DebitInput{
		UserID:             fixture.userID,
		Amount:             1.25,
		SourceRequestLogID: "req-credit-1",
	}); err != nil {
		t.Fatalf("seed debit: %v", err)
	}
	adminCookie, _, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/credits/transactions", nil, adminCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("list transactions status = %d, body=%s", w.Code, w.Body.String())
	}

	transactions := decodeCreditTransactionsResponse(t, w.Body.Bytes())
	grant := findCreditTransactionByType(t, transactions, credit.TransactionTypeGrant)
	if grant.Username != "user" || grant.ActorUsername != "admin" {
		t.Fatalf("grant metadata = target:%q actor:%q, want user/admin", grant.Username, grant.ActorUsername)
	}
	debit := findCreditTransactionByType(t, transactions, credit.TransactionTypeDebit)
	if debit.Username != "user" || debit.Model != "gpt-5" || debit.RequestTime.IsZero() {
		t.Fatalf("debit metadata not populated: %+v", debit)
	}
	if debit.InputTokens != 1200 || debit.OutputTokens != 450 || debit.CacheReadInputTokens != 300 {
		t.Fatalf("debit token metadata not populated: %+v", debit)
	}
	if debit.InputCost != 0.10 || debit.OutputCost != 0.20 || debit.CacheReadCost != 0.03 {
		t.Fatalf("debit cost metadata not populated: %+v", debit)
	}
	if bytes.Contains(w.Body.Bytes(), []byte("providerName")) || bytes.Contains(w.Body.Bytes(), []byte("endpoint")) {
		t.Fatalf("credit transactions response exposed hidden channel details: %s", w.Body.String())
	}
}

func TestCreditHandlerShowsChecksToUsersAsAmountOnly(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	mustGrantCreditForHandlerTest(t, fixture, fixture.userID, 10, "seed balance")
	seedRequestLogForCreditHandlerTest(t, fixture, "check-1", 1.25, "gpt-5", "/v1/responses", "Codex")
	if _, err := fixture.db.Exec("UPDATE request_logs SET client_id = ?", requestlog.DegradeCheckClient); err != nil {
		t.Fatal(err)
	}
	if _, _, err := fixture.credit.Debit(context.Background(), credit.DebitInput{UserID: fixture.userID, Amount: 1.25, SourceRequestLogID: "check-1"}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/credits/transactions", "/api/credits/me"} {
		cookie, _, _ := loginViaHandler(t, fixture, "user", "user-password")
		w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, path, nil, cookie, "")
		debit := findCreditTransactionByType(t, decodeCreditTransactionsResponse(t, w.Body.Bytes()), credit.TransactionTypeDebit)
		if debit.Amount != 1.25 || debit.BalanceAfter != 8.75 || debit.Remark != "System check" || debit.Model != "" || debit.SourceRequestLogID != "" || debit.InputTokens != 0 || debit.InputCost != 0 {
			t.Errorf("%s: %+v", path, debit)
		}
	}
	cookie, _, _ := loginViaHandler(t, fixture, "admin", "admin-password")
	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/credits/transactions", nil, cookie, "")
	if debit := findCreditTransactionByType(t, decodeCreditTransactionsResponse(t, w.Body.Bytes()), credit.TransactionTypeDebit); debit.Model != "gpt-5" || debit.SourceRequestLogID != "check-1" {
		t.Errorf("administrator: %+v", debit)
	}
}

func mustGrantCreditForHandlerTest(t *testing.T, fixture webAuthHandlerFixture, targetUserID string, amount float64, remark string) {
	t.Helper()

	if _, _, err := fixture.creditSvc.GrantCredit(context.Background(), credit.GrantCreditCommand{
		ActorUserID:  fixture.adminID,
		TargetUserID: targetUserID,
		Amount:       amount,
		Remark:       remark,
	}); err != nil {
		t.Fatalf("grant seed credit: %v", err)
	}
}

func decodeCreditTransactionsResponse(t *testing.T, data []byte) []credit.Transaction {
	t.Helper()

	var body struct {
		Transactions []credit.Transaction `json:"transactions"`
		Total        int64                `json:"total"`
		HasMore      bool                 `json:"hasMore"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatalf("decode credit transactions response: %v", err)
	}
	return body.Transactions
}

func hasCreditTransactionForUser(transactions []credit.Transaction, userID string) bool {
	for _, tx := range transactions {
		if tx.UserID == userID {
			return true
		}
	}
	return false
}

func assertGrantActorRedactedForUser(t *testing.T, transaction credit.Transaction, wantRemark string) {
	t.Helper()

	if transaction.Type != credit.TransactionTypeGrant {
		t.Fatalf("transaction type = %q, want grant: %+v", transaction.Type, transaction)
	}
	if transaction.Remark != wantRemark {
		t.Fatalf("grant remark = %q, want %q", transaction.Remark, wantRemark)
	}
	if transaction.ActorUserID != "" || transaction.ActorUsername != "" {
		t.Fatalf("grant actor metadata exposed to user: actorUserId=%q actorUsername=%q", transaction.ActorUserID, transaction.ActorUsername)
	}
}

func findCreditTransactionByType(t *testing.T, transactions []credit.Transaction, typ string) credit.Transaction {
	t.Helper()

	for _, tx := range transactions {
		if tx.Type == typ {
			return tx
		}
	}
	t.Fatalf("transaction type %s not found in %+v", typ, transactions)
	return credit.Transaction{}
}

func seedRequestLogForCreditHandlerTest(t *testing.T, fixture webAuthHandlerFixture, id string, price float64, model, endpoint, providerName string) {
	t.Helper()

	_, err := fixture.db.Exec(`
		INSERT INTO request_logs (
			id, status, initial_time, complete_time, provider, provider_name, model, input_tokens, output_tokens,
			cache_creation_input_tokens, cache_read_input_tokens, price, input_cost, output_cost,
			cache_creation_cost, cache_read_cost, stream, endpoint
		) VALUES (?, 'completed', ?, ?, 'openai', ?, ?, 1200, 450, 0, 300, ?, 0.10, 0.20, 0, 0.03, 0, ?)`,
		id, time.Now().UTC(), time.Now().UTC(), providerName, model, price, endpoint,
	)
	if err != nil {
		t.Fatalf("seed request log %s: %v", id, err)
	}
}
