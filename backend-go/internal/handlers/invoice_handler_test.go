package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/invoice"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

func TestPortalUserCanIssueListAndViewOwnInvoice(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	userCookie, csrfToken, _ := loginViaHandler(t, fixture, "user", "user-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"creditAmount": "1000",
	}, userCookie, csrfToken)
	if w.Code != http.StatusCreated {
		t.Fatalf("issue status = %d, body=%s", w.Code, w.Body.String())
	}
	var issued struct {
		Invoice invoice.Invoice `json:"invoice"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &issued); err != nil {
		t.Fatalf("decode issued invoice: %v", err)
	}
	if !strings.HasPrefix(issued.Invoice.InvoiceNumber, "I") || issued.Invoice.CreditAmount != "1,000.00" {
		t.Fatalf("issued invoice = %+v", issued.Invoice)
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoices", nil, userCookie, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), issued.Invoice.InvoiceNumber) {
		t.Fatalf("list status = %d, body=%s", w.Code, w.Body.String())
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoices/"+issued.Invoice.InvoiceNumber, nil, userCookie, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "HK$1,000.00") {
		t.Fatalf("view status = %d, body=%s", w.Code, w.Body.String())
	}
	if contentType := w.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/html") {
		t.Fatalf("Content-Type = %q", contentType)
	}

	other, err := fixture.svc.CreateUser(context.Background(), "other-user", "strong-password", webauth.RoleUser)
	if err != nil {
		t.Fatalf("create other user: %v", err)
	}
	otherCookie, _, _ := loginViaHandler(t, fixture, other.Username, "strong-password")
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoices/"+issued.Invoice.InvoiceNumber, nil, otherCookie, "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("other user view status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestPortalInvoiceIssueRequiresCSRFAndNormalUser(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	userCookie, _, _ := loginViaHandler(t, fixture, "user", "user-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"creditAmount": "1000",
	}, userCookie, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status = %d, want %d", w.Code, http.StatusForbidden)
	}

	adminCookie, adminCSRF, _ := loginViaHandler(t, fixture, "admin", "admin-password")
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"creditAmount": "1000",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusForbidden {
		t.Fatalf("admin issue status = %d, want %d", w.Code, http.StatusForbidden)
	}
}
