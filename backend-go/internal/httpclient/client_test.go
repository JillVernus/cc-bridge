package httpclient

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBufferedResponsesAreCapped(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		chunk := make([]byte, 1<<20)
		for i := 0; i < MaxBufferedResponseBytes/len(chunk)+1; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	standard := GetManager().GetStandardClient(30*time.Second, false, 0)
	stream := GetManager().GetStreamClient(false, 0)
	tests := []struct {
		name   string
		client *http.Client
		status int
		capped bool
	}{
		{"standard success", standard, http.StatusOK, true},
		{"standard error", standard, http.StatusBadGateway, true},
		{"stream error", stream, http.StatusBadGateway, true},
		{"stream success", stream, http.StatusOK, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status = tt.status
			resp, err := tt.client.Get(server.URL)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			defer resp.Body.Close()
			n, err := io.Copy(io.Discard, resp.Body)
			var tooLarge *http.MaxBytesError
			if got := errors.As(err, &tooLarge); got != tt.capped {
				t.Fatalf("read %d bytes, err = %v, want capped = %v", n, err, tt.capped)
			}
			if tt.capped && n > MaxBufferedResponseBytes {
				t.Fatalf("read %d bytes past the cap", n)
			}
		})
	}
}
