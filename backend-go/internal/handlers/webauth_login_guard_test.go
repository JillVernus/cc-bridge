package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

func TestLoginRefusesNonJSONAndOversizedBodies(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	valid := `{"username":"admin","password":"admin-password"}`
	tests := []struct {
		name, contentType, body string
		want                    int
	}{
		{"json", "application/json; charset=utf-8", valid, http.StatusOK},
		{"cross-site simple request", "text/plain", valid, http.StatusUnsupportedMediaType},
		{"no content type", "", valid, http.StatusUnsupportedMediaType},
		{"oversized", "application/json", `{"username":"` + strings.Repeat("a", 70*1024) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(tt.body))
			if tt.contentType != "" {
				req.Header.Set("Content-Type", tt.contentType)
			}
			w := httptest.NewRecorder()
			fixture.router.ServeHTTP(w, req)
			if w.Code != tt.want {
				t.Fatalf("status = %d, want %d; body=%s", w.Code, tt.want, w.Body.String())
			}
			if tt.want != http.StatusOK && len(w.Result().Cookies()) != 0 {
				t.Fatal("a refused login set a cookie")
			}
		})
	}
}

func TestEndWithWebSessionStopsOpenStream(t *testing.T) {
	tests := map[string]func(ctx context.Context, svc *webauth.Service, adminID string) error{
		"revoked": func(ctx context.Context, svc *webauth.Service, id string) error { return svc.RevokeSessions(ctx, id) },
		"demoted": func(ctx context.Context, svc *webauth.Service, id string) error {
			if _, err := svc.CreateUser(ctx, "second-admin", "strong-password", webauth.RoleAdmin); err != nil {
				return err
			}
			return svc.SetRole(ctx, "", id, webauth.RoleUser)
		},
		"unchanged": nil,
	}
	for name, revoke := range tests {
		t.Run(name, func(t *testing.T) {
			fixture := setupWebAuthHandlerFixture(t, "development")
			cookie, _, user := loginViaHandler(t, fixture, "admin", "admin-password")

			ended := make(chan bool, 1)
			router := gin.New()
			router.GET("/stream", middleware.RequireWebAuth(fixture.svc), middleware.EndWithWebSession(fixture.svc, 20*time.Millisecond), func(c *gin.Context) {
				if revoke != nil {
					if err := revoke(context.Background(), fixture.svc, user.ID); err != nil {
						t.Errorf("revoke: %v", err)
					}
				}
				wait := 5 * time.Second
				if revoke == nil {
					wait = 300 * time.Millisecond
				}
				select {
				case <-c.Request.Context().Done():
					ended <- true
				case <-time.After(wait):
					ended <- false
				}
			})
			req := httptest.NewRequest(http.MethodGet, "/stream", nil)
			req.AddCookie(cookie)
			router.ServeHTTP(httptest.NewRecorder(), req)
			if got, want := <-ended, revoke != nil; got != want {
				t.Fatalf("stream ended = %v, want %v", got, want)
			}
		})
	}
}
