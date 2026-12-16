package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/invoice"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

func TestAdminIssuesAndPortalUserViewsOwnInvoiceByDefault(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	adminCookie, adminCSRF, _ := loginViaHandler(t, fixture, "admin", "admin-password")
	userCookie, userCSRF, _ := loginViaHandler(t, fixture, "user", "user-password")

	// By default, portal users cannot self-issue invoices and GET /api/invoices reports allowUserSelfIssue=false.
	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoices", nil, userCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("initial list status = %d, body=%s", w.Code, w.Body.String())
	}
	var initialList struct {
		Invoices           []invoice.Invoice `json:"invoices"`
		AllowUserSelfIssue bool              `json:"allowUserSelfIssue"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &initialList); err != nil {
		t.Fatalf("decode initial list: %v", err)
	}
	if initialList.AllowUserSelfIssue {
		t.Fatalf("expected allowUserSelfIssue=false by default")
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"creditAmount": "1000",
	}, userCookie, userCSRF)
	if w.Code != http.StatusForbidden {
		t.Fatalf("default user self-issue status = %d, want 403; body=%s", w.Code, w.Body.String())
	}

	// Admin issues an invoice for the portal user.
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"userId":       fixture.userID,
		"creditAmount": "1000",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusCreated {
		t.Fatalf("admin issue status = %d, body=%s", w.Code, w.Body.String())
	}
	var issued struct {
		Invoice invoice.Invoice `json:"invoice"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &issued); err != nil {
		t.Fatalf("decode issued invoice: %v", err)
	}
	if !strings.HasPrefix(issued.Invoice.InvoiceNumber, "I") ||
		issued.Invoice.UserID != fixture.userID ||
		issued.Invoice.Username != "user" ||
		issued.Invoice.CreditAmount != "1,000.00" {
		t.Fatalf("issued invoice = %+v", issued.Invoice)
	}

	// Target portal user can list and view/print their invoice.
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

	// Admin enables self-issue: portal user can self-issue for themselves, but still cannot issue for another user.
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/invoice/settings", gin.H{
		"allowUserSelfIssue": true,
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusOK {
		t.Fatalf("enable self-issue status = %d, body=%s", w.Code, w.Body.String())
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"userId":       other.ID,
		"creditAmount": "500",
	}, userCookie, userCSRF)
	if w.Code != http.StatusForbidden {
		t.Fatalf("user issuing for another user status = %d, want 403; body=%s", w.Code, w.Body.String())
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"creditAmount": "500",
	}, userCookie, userCSRF)
	if w.Code != http.StatusCreated {
		t.Fatalf("user self-issue when enabled status = %d, body=%s", w.Code, w.Body.String())
	}
}

func TestPortalInvoiceIssueRequiresCSRFAndValidTargetUser(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	userCookie, _, _ := loginViaHandler(t, fixture, "user", "user-password")
	adminCookie, adminCSRF, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	// Missing CSRF rejected for both user and admin.
	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"creditAmount": "1000",
	}, userCookie, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("user missing CSRF status = %d, want %d", w.Code, http.StatusForbidden)
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"userId":       fixture.userID,
		"creditAmount": "1000",
	}, adminCookie, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("admin missing CSRF status = %d, want %d", w.Code, http.StatusForbidden)
	}

	// Admin target validation: missing userId (400), admin target (400), nonexistent user (404).
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"creditAmount": "1000",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("admin missing userId status = %d, want 400", w.Code)
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"userId":       fixture.adminID,
		"creditAmount": "1000",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("admin targeting admin status = %d, want 400", w.Code)
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"userId":       "nonexistent-id",
		"creditAmount": "1000",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusNotFound {
		t.Fatalf("admin targeting nonexistent user status = %d, want 404", w.Code)
	}
}

func TestAdminConfiguresInvoiceSettingsImagesAndUserBillingProfile(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	adminCookie, adminCSRF, _ := loginViaHandler(t, fixture, "admin", "admin-password")
	userCookie, userCSRF, _ := loginViaHandler(t, fixture, "user", "user-password")

	// Portal user cannot read/modify provider invoice settings, branding images, or user billing profile.
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/invoice/settings", nil},
		{http.MethodPut, "/api/invoice/settings", gin.H{"companyName": "Hacker Co"}},
		{http.MethodGet, "/api/invoice/settings/assets/logo", nil},
		{http.MethodPost, "/api/invoice/settings/assets/logo", nil},
		{http.MethodDelete, "/api/invoice/settings/assets/logo", nil},
		{http.MethodGet, "/api/invoice/settings/assets/qr", nil},
		{http.MethodPost, "/api/invoice/settings/assets/qr", nil},
		{http.MethodDelete, "/api/invoice/settings/assets/qr", nil},
		{http.MethodPut, "/api/users/" + fixture.userID + "/billing", gin.H{"companyName": "Self Edit Co"}},
	} {
		w := performWebAuthJSONRequest(t, fixture.router, tc.method, tc.path, tc.body, userCookie, userCSRF)
		if w.Code != http.StatusForbidden {
			t.Fatalf("portal user %s %s status = %d, want 403", tc.method, tc.path, w.Code)
		}
	}

	// Admin preview returns 404 before any DB logo is uploaded.
	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoice/settings/assets/logo", nil, adminCookie, "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing DB asset preview status = %d, want 404", w.Code)
	}

	// Admin updates service provider settings (enabling self-issue to exercise both admin & user flows).
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/invoice/settings", gin.H{
		"companyName":        "Provider Co Limited",
		"allowUserSelfIssue": true,
		"bankName":           "Bank of Hong Kong",
		"bankCode":           "012",
		"branchCode":         "345",
		"accountNumber":      "999-888-777",
		"accountHolder":      "Provider Co Limited",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusOK {
		t.Fatalf("update invoice settings status = %d, body=%s", w.Code, w.Body.String())
	}

	// Admin uploads logo and stamp PNGs.
	pngBytes := encodeHandlerTestPNG(t)
	for _, kind := range []string{"logo", "stamp"} {
		w = performMultipartUpload(t, fixture.router, "/api/invoice/settings/assets/"+kind, "file", kind+".png", pngBytes, adminCookie, adminCSRF)
		if w.Code != http.StatusOK {
			t.Fatalf("upload %s status = %d, body=%s", kind, w.Code, w.Body.String())
		}
	}

	// Admin preview endpoint serves uploaded DB PNG with no-cache; legacy /api/invoice-assets/logo.png remains isolated from DB.
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoice/settings/assets/logo", nil, adminCookie, "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("admin asset preview status = %d, content-type = %q, cache = %q", w.Code, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"))
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoice-assets/logo.png", nil, userCookie, "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("legacy static asset route leaked DB asset: status = %d, want 404", w.Code)
	}

	// Upload validation: invalid kind (400), SVG payload (400), oversized >2MiB payload (413).
	w = performMultipartUpload(t, fixture.router, "/api/invoice/settings/assets/banner", "file", "x.png", pngBytes, adminCookie, adminCSRF)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid kind status = %d, want 400", w.Code)
	}
	w = performMultipartUpload(t, fixture.router, "/api/invoice/settings/assets/logo", "file", "x.svg", []byte("<svg></svg>"), adminCookie, adminCSRF)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("svg upload status = %d, want 400", w.Code)
	}
	oversized := make([]byte, invoice.MaxAssetSizeBytes+128*1024)
	w = performMultipartUpload(t, fixture.router, "/api/invoice/settings/assets/logo", "file", "big.png", oversized, adminCookie, adminCSRF)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload status = %d, want 413; body=%s", w.Code, w.Body.String())
	}

	// Billing profile rejects admin target (400) and nonexistent user (404).
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/users/"+fixture.adminID+"/billing", gin.H{
		"companyName": "Admin Billing",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("admin target billing status = %d, want 400", w.Code)
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/users/nonexistent-id/billing", gin.H{
		"companyName": "Missing User",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing user billing status = %d, want 404", w.Code)
	}

	// Admin sets customer billing profile on the portal user.
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/users/"+fixture.userID+"/billing", gin.H{
		"companyName": "Customer Holdings Limited",
		"address":     "Suite 100\nCentral, Hong Kong",
		"attn":        "Jane Doe",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusOK {
		t.Fatalf("set billing profile status = %d, body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "Customer Holdings Limited") {
		t.Fatalf("billing response missing company name: %s", w.Body.String())
	}

	// Portal user self-issues an invoice and receives all configured variables + embedded images.
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"creditAmount": "500",
	}, userCookie, userCSRF)
	if w.Code != http.StatusCreated {
		t.Fatalf("issue status = %d, body=%s", w.Code, w.Body.String())
	}
	var issued struct {
		Invoice invoice.Invoice `json:"invoice"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &issued); err != nil {
		t.Fatalf("decode issued invoice: %v", err)
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoices/"+issued.Invoice.InvoiceNumber, nil, userCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("view invoice status = %d, body=%s", w.Code, w.Body.String())
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self' data:") {
		t.Fatalf("CSP = %q, want img-src 'self' data:", csp)
	}
	body := w.Body.String()
	for _, expected := range []string{
		"Provider Co Limited",
		"Bank of Hong Kong",
		"999-888-777",
		"Customer Holdings Limited",
		"Suite 100<br />Central, Hong Kong",
		"Jane Doe",
		"data:image/png;base64,",
		"HK$500.00",
	} {
		if !strings.Contains(body, expected) {
			t.Errorf("invoice HTML missing %q", expected)
		}
	}

	// Admin deletes stamp asset.
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodDelete, "/api/invoice/settings/assets/stamp", nil, adminCookie, adminCSRF)
	if w.Code != http.StatusOK {
		t.Fatalf("delete stamp status = %d, body=%s", w.Code, w.Body.String())
	}
	var settings invoice.ProviderSettings
	if err := json.Unmarshal(w.Body.Bytes(), &settings); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if !settings.HasLogo || settings.HasStamp {
		t.Fatalf("unexpected asset flags after stamp delete: %+v", settings)
	}

	// Admin validation rejects invalid currency, currency rate, payment method, and unsafe payment URL.
	for _, payload := range []gin.H{
		{"currency": "123"},
		{"currencyPerCredit": "0"},
		{"currencyPerCredit": "-2"},
		{"currencyPerCredit": "0.1234567"},
		{"currencyPerCredit": "abc"},
		{"paymentMethod": "wire"},
		{"onlinePaymentUrl": "javascript:alert(1)"},
		{"onlinePaymentUrl": "https://stripe.com@evil.example.com/pay"},
	} {
		w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/invoice/settings", payload, adminCookie, adminCSRF)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid settings %+v status = %d, want 400", payload, w.Code)
		}
	}

	// Admin switches currency to USD with a custom currency-per-credit rate and enables online payment with QR image + URL.
	w = performMultipartUpload(t, fixture.router, "/api/invoice/settings/assets/qr", "file", "qr.png", pngBytes, adminCookie, adminCSRF)
	if w.Code != http.StatusOK {
		t.Fatalf("upload qr status = %d, body=%s", w.Code, w.Body.String())
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoice/settings/assets/qr", nil, adminCookie, "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("admin qr preview status = %d, content-type = %q, cache = %q", w.Code, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"))
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/invoice/settings", gin.H{
		"companyName":          "Provider Co Limited",
		"currency":             "USD",
		"currencyPerCredit":    "0.13",
		"allowUserSelfIssue":   true,
		"paymentMethod":        "online",
		"bankName":             "Bank of Hong Kong",
		"accountNumber":        "999-888-777",
		"onlinePaymentUrl":     "https://pay.example.com/invoice",
		"onlinePaymentMessage": "Accept Alipay & WeChat Pay",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusOK {
		t.Fatalf("update online payment settings status = %d, body=%s", w.Code, w.Body.String())
	}

	// Portal user list endpoint exposes active currency and conversion rate alongside historical records.
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoices", nil, userCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("list invoices status = %d, body=%s", w.Code, w.Body.String())
	}
	var listResp struct {
		Invoices          []invoice.Invoice `json:"invoices"`
		Currency          string            `json:"currency"`
		CurrencyPerCredit string            `json:"currencyPerCredit"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode invoice list: %v", err)
	}
	if listResp.Currency != "USD" || listResp.CurrencyPerCredit != "0.13" || len(listResp.Invoices) != 1 || listResp.Invoices[0].Currency != "HKD" || listResp.Invoices[0].CurrencyPerCredit != "1" {
		t.Fatalf("unexpected invoice list currency snapshot: %+v", listResp)
	}

	// Portal user issues a USD online-payment invoice; bank details are hidden while QR, URL, rate, and converted total render.
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"creditAmount": "300",
	}, userCookie, userCSRF)
	if w.Code != http.StatusCreated {
		t.Fatalf("issue USD invoice status = %d, body=%s", w.Code, w.Body.String())
	}
	var usdIssued struct {
		Invoice invoice.Invoice `json:"invoice"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &usdIssued); err != nil {
		t.Fatalf("decode USD invoice: %v", err)
	}
	if usdIssued.Invoice.Currency != "USD" || usdIssued.Invoice.CreditQuantity != "300" || usdIssued.Invoice.CreditAmount != "39.00" || usdIssued.Invoice.CurrencyPerCredit != "0.13" {
		t.Fatalf("unexpected usdIssued invoice: %+v", usdIssued.Invoice)
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoices/"+usdIssued.Invoice.InvoiceNumber, nil, userCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("view USD invoice status = %d, body=%s", w.Code, w.Body.String())
	}
	usdBody := w.Body.String()
	for _, expected := range []string{
		"Rate: 1 credit = US$0.13",
		"Currency: USD",
		"<td>300</td>",
		"US$39.00",
		"https://pay.example.com/invoice",
		"Accept Alipay &amp; WeChat Pay",
		"Online payment QR code",
	} {
		if !strings.Contains(usdBody, expected) {
			t.Errorf("USD invoice HTML missing %q", expected)
		}
	}
	if strings.Contains(usdBody, "Bank of Hong Kong") || strings.Contains(usdBody, "999-888-777") {
		t.Errorf("USD online invoice unexpectedly showed bank account details")
	}

	// Admin invoice list sees all users' invoices alongside active currency and conversion rate.
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/invoices", nil, adminCookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("admin list invoices status = %d, body=%s", w.Code, w.Body.String())
	}
	var adminListResp struct {
		Invoices          []invoice.Invoice `json:"invoices"`
		Currency          string            `json:"currency"`
		CurrencyPerCredit string            `json:"currencyPerCredit"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &adminListResp); err != nil {
		t.Fatalf("decode admin invoice list: %v", err)
	}
	if adminListResp.Currency != "USD" || adminListResp.CurrencyPerCredit != "0.13" || len(adminListResp.Invoices) != 2 {
		t.Fatalf("unexpected admin invoice list: %+v", adminListResp)
	}

	// Admin deletes QR asset.
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodDelete, "/api/invoice/settings/assets/qr", nil, adminCookie, adminCSRF)
	if w.Code != http.StatusOK {
		t.Fatalf("delete qr status = %d, body=%s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &settings); err != nil {
		t.Fatalf("decode settings after qr delete: %v", err)
	}
	if settings.HasQR {
		t.Fatalf("expected HasQR=false after delete: %+v", settings)
	}

	// Calculated invoice totals below 0.01 or above the maximum return 400 Bad Request instead of 500.
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/invoice/settings", gin.H{
		"currency":           "USD",
		"currencyPerCredit":  "0.001",
		"allowUserSelfIssue": true,
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusOK {
		t.Fatalf("update tiny rate status = %d, body=%s", w.Code, w.Body.String())
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"creditAmount": "1",
	}, userCookie, userCSRF)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("tiny total issue status = %d, want 400; body=%s", w.Code, w.Body.String())
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/invoice/settings", gin.H{
		"currency":          "JPY",
		"currencyPerCredit": "1000",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusOK {
		t.Fatalf("update large rate status = %d, body=%s", w.Code, w.Body.String())
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/invoices", gin.H{
		"userId":       fixture.userID,
		"creditAmount": "999999999",
	}, adminCookie, adminCSRF)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("huge total issue status = %d, want 400; body=%s", w.Code, w.Body.String())
	}
}

func encodeHandlerTestPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 12, G: 34, B: 56, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode PNG: %v", err)
	}
	return buf.Bytes()
}

func performMultipartUpload(
	t *testing.T,
	router *gin.Engine,
	path string,
	fieldName string,
	fileName string,
	content []byte,
	cookie *http.Cookie,
	csrfToken string,
) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile(fieldName, fileName)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, path, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if csrfToken != "" {
		req.Header.Set("X-CSRF-Token", csrfToken)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}
