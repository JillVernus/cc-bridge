package forwardproxy

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

// testJWT builds a signature-free JWT carrying the given claims payload. The decoder only
// reads the payload segment, so header and signature can be anything.
func testJWT(payload string) string {
	return "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".sig"
}

// Synthetic ChatGPT claims: account, plan and user live under the namespaced auth
// claim, not at the top level.
const testCodexAccessTokenClaims = `{
	"exp": 1790000000,
	"https://api.openai.com/auth": {
		"chatgpt_account_id": "00000000-0000-4000-8000-000000000001",
		"chatgpt_plan_type": "team",
		"chatgpt_user_id": "user-demo"
	},
	"https://api.openai.com/profile": {
		"email": "someone@example.com",
		"email_verified": true,
		"name": "Demo User"
	}
}`

func TestCodexAccountFromRequestHeaders(t *testing.T) {
	tests := []struct {
		name        string
		headers     map[string]string
		nilHeader   bool
		wantOK      bool
		wantAccount string
		wantPlan    string
		wantUser    string
	}{
		{
			name:        "bearer access token",
			headers:     map[string]string{"Authorization": "Bearer " + testJWT(testCodexAccessTokenClaims)},
			wantOK:      true,
			wantAccount: "00000000-0000-4000-8000-000000000001",
			wantPlan:    "team",
			wantUser:    "user-demo",
		},
		{
			name:        "lowercase scheme",
			headers:     map[string]string{"Authorization": "bearer " + testJWT(testCodexAccessTokenClaims)},
			wantOK:      true,
			wantAccount: "00000000-0000-4000-8000-000000000001",
			wantPlan:    "team",
			wantUser:    "user-demo",
		},
		{
			name:        "bare token without scheme",
			headers:     map[string]string{"Authorization": testJWT(testCodexAccessTokenClaims)},
			wantOK:      true,
			wantAccount: "00000000-0000-4000-8000-000000000001",
			wantPlan:    "team",
		},
		{
			name:        "account header only",
			headers:     map[string]string{"Chatgpt-Account-Id": "acct-from-header"},
			wantOK:      true,
			wantAccount: "acct-from-header",
		},
		{
			name: "account header fills in when claim is empty",
			headers: map[string]string{
				"Authorization":      "Bearer " + testJWT(`{"https://api.openai.com/auth": {"chatgpt_plan_type": "plus"}}`),
				"Chatgpt-Account-Id": "acct-from-header",
			},
			wantOK:      true,
			wantAccount: "acct-from-header",
			wantPlan:    "plus",
		},
		{
			name: "token wins over account header",
			headers: map[string]string{
				"Authorization":      "Bearer " + testJWT(testCodexAccessTokenClaims),
				"Chatgpt-Account-Id": "acct-from-header",
			},
			wantOK:      true,
			wantAccount: "00000000-0000-4000-8000-000000000001",
			wantPlan:    "team",
		},
		{
			name:    "no credentials at all",
			headers: map[string]string{},
			wantOK:  false,
		},
		{
			name:      "nil header map",
			nilHeader: true,
			wantOK:    false,
		},
		{
			name:    "claims without the auth namespace",
			headers: map[string]string{"Authorization": "Bearer " + testJWT(`{"exp": 1790000000, "email": "someone@example.com"}`)},
			wantOK:  false,
		},
		{
			name:    "not a jwt",
			headers: map[string]string{"Authorization": "Bearer sk-not-a-jwt"},
			wantOK:  false,
		},
		{
			name:    "payload is not base64",
			headers: map[string]string{"Authorization": "Bearer header.!!!not-base64!!!.sig"},
			wantOK:  false,
		},
		{
			name:    "payload is not json",
			headers: map[string]string{"Authorization": "Bearer " + testJWT(`not json at all`)},
			wantOK:  false,
		},
		{
			name:    "unsupported auth scheme",
			headers: map[string]string{"Authorization": "Basic " + testJWT(testCodexAccessTokenClaims)},
			wantOK:  false,
		},
		{
			name:    "oversized credential is not decoded",
			headers: map[string]string{"Authorization": "Bearer " + strings.Repeat("A", maxInterceptedBearerLength+1)},
			wantOK:  false,
		},
		{
			name:    "whitespace only",
			headers: map[string]string{"Authorization": "   ", "Chatgpt-Account-Id": "  "},
			wantOK:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var headers http.Header
			if !tc.nilHeader {
				headers = http.Header{}
				for key, value := range tc.headers {
					headers.Set(key, value)
				}
			}

			account, ok := codexAccountFromRequestHeaders(headers)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (account %+v)", ok, tc.wantOK, account)
			}
			if !tc.wantOK {
				if account != (interceptedCodexAccount{}) {
					t.Fatalf("account = %+v, want zero value when unresolved", account)
				}
				return
			}
			if account.AccountID != tc.wantAccount {
				t.Fatalf("AccountID = %q, want %q", account.AccountID, tc.wantAccount)
			}
			if account.PlanType != tc.wantPlan {
				t.Fatalf("PlanType = %q, want %q", account.PlanType, tc.wantPlan)
			}
			if tc.wantUser != "" && account.UserID != tc.wantUser {
				t.Fatalf("UserID = %q, want %q", account.UserID, tc.wantUser)
			}
		})
	}
}

// The token must never leak out of the decoder, since nothing downstream is allowed to persist
// it — only the derived identity.
func TestCodexAccountFromRequestHeaders_DoesNotCarryTheToken(t *testing.T) {
	token := testJWT(testCodexAccessTokenClaims)
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+token)

	account, ok := codexAccountFromRequestHeaders(headers)
	if !ok {
		t.Fatalf("expected the account to resolve")
	}
	for field, value := range map[string]string{
		"AccountID": account.AccountID,
		"PlanType":  account.PlanType,
		"UserID":    account.UserID,
	} {
		if strings.Contains(value, token) {
			t.Fatalf("%s carries the bearer token", field)
		}
	}
}

func TestMaskCodexAccountID(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "uuid", in: "00000000-0000-4000-8000-000000000001", want: "00000000...0001"},
		{name: "short ids are left alone", in: "acct-12", want: "acct-12"},
		{name: "exactly twelve", in: "123456789012", want: "123456789012"},
		{name: "empty", in: "", want: ""},
		{name: "whitespace trimmed", in: "  00000000-0000-4000-8000-000000000001  ", want: "00000000...0001"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := maskCodexAccountID(tc.in); got != tc.want {
				t.Fatalf("maskCodexAccountID(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// The profile claim is the only place an access token names its owner, and it must never come
// back out unmasked.
func TestCodexAccountFromRequestHeaders_ReadsTheProfileClaimMasked(t *testing.T) {
	account, ok := codexAccountFromRequestHeaders(http.Header{
		"Authorization": []string{"Bearer " + testJWT(testCodexAccessTokenClaims)},
	})
	if !ok {
		t.Fatal("expected the account to resolve")
	}
	if account.Email != "s***@example.com" {
		t.Fatalf("Email = %q, want the masked form", account.Email)
	}
	if account.Name != "Demo User" {
		t.Fatalf("Name = %q, want Demo User", account.Name)
	}

	// A token without the claim resolves without an identity rather than failing.
	bare, ok := codexAccountFromRequestHeaders(http.Header{
		"Authorization": []string{"Bearer " + testJWT(`{"https://api.openai.com/auth":{"chatgpt_account_id":"acct"}}`)},
	})
	if !ok || bare.AccountID != "acct" {
		t.Fatalf("expected a bare token to still resolve, got %+v ok=%v", bare, ok)
	}
	if bare.Email != "" || bare.Name != "" {
		t.Fatalf("expected no identity from a profile-less token, got %+v", bare)
	}
}

func TestMaskCodexEmail(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"someone@example.com", "s***@example.com"},
		{"  demo@example.com  ", "d***@example.com"},
		{"a@b.co", "a***@b.co"},
		// Not an address: dropped rather than guessed at, so nothing leaks through unmasked.
		{"not-an-email", ""},
		{"@example.com", ""},
		{"trailing@", ""},
		{"", ""},
	}

	for _, tt := range tests {
		if got := maskCodexEmail(tt.in); got != tt.want {
			t.Fatalf("maskCodexEmail(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
