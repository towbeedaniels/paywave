package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func adminNext(called *bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		*called = true
		w.WriteHeader(http.StatusOK)
	})
}

func TestAdminAuthenticate(t *testing.T) {
	cases := []struct {
		name       string
		configured string
		header     string
		wantStatus int
		wantNext   bool
	}{
		{"not configured disables api", "", "Bearer anything", http.StatusServiceUnavailable, false},
		{"not configured no header", "", "", http.StatusServiceUnavailable, false},
		{"missing header", "s3cret", "", http.StatusUnauthorized, false},
		{"malformed header", "s3cret", "Bearer", http.StatusUnauthorized, false},
		{"wrong key", "s3cret", "Bearer wrong", http.StatusUnauthorized, false},
		{"wrong length key", "s3cret", "Bearer s", http.StatusUnauthorized, false},
		{"correct key", "s3cret", "Bearer s3cret", http.StatusOK, true},
		{"correct key lowercase scheme", "s3cret", "bearer s3cret", http.StatusOK, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			handler := AdminAuthenticate(tc.configured, nil)(adminNext(&called))
			req := httptest.NewRequest(http.MethodPost, "/v1/admin/merchants", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if called != tc.wantNext {
				t.Errorf("next called = %v, want %v", called, tc.wantNext)
			}
		})
	}
}
