package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func okPinger() fakePinger   { return fakePinger{} }
func downPinger() fakePinger { return fakePinger{err: errors.New("connection refused")} }
func newHandler() *HealthHandler {
	return NewHealthHandler(okPinger(), okPinger(), time.Second)
}

func TestLivenessDoesNotTouchDependencies(t *testing.T) {
	h := NewHealthHandler(downPinger(), downPinger(), time.Second)
	rec := httptest.NewRecorder()
	h.Liveness(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("Liveness status = %d, want %d (dependencies must not matter)", rec.Code, http.StatusOK)
	}
}

func TestReadinessUp(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandler().Readiness(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("Readiness status = %d, want %d (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	var resp struct {
		Status bool              `json:"status"`
		Data   map[string]string `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	if !resp.Status || resp.Data["postgres"] != "up" || resp.Data["redis"] != "up" {
		t.Errorf("envelope = %+v, want status=true and both dependencies up", resp)
	}
}

func TestReadinessDownReportsPerDependency(t *testing.T) {
	cases := []struct {
		name      string
		handler   *HealthHandler
		wantDown  string
		wantOther string
	}{
		{"postgres down", NewHealthHandler(downPinger(), okPinger(), time.Second), "postgres", "redis"},
		{"redis down", NewHealthHandler(okPinger(), downPinger(), time.Second), "redis", "postgres"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tc.handler.Readiness(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("Readiness status = %d, want %d (body=%s)", rec.Code, http.StatusServiceUnavailable, rec.Body.String())
			}
			var resp struct {
				Status bool              `json:"status"`
				Data   map[string]string `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode envelope: %v", err)
			}
			if resp.Status {
				t.Errorf("envelope status = true, want false")
			}
			if resp.Data[tc.wantDown] != "down" || resp.Data[tc.wantOther] != "up" {
				t.Errorf("checks = %v, want %s=down %s=up", resp.Data, tc.wantDown, tc.wantOther)
			}
		})
	}
}
