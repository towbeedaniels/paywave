package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func decode(t *testing.T, rec *httptest.ResponseRecorder) Response {
	t.Helper()
	var resp Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response body is not the envelope: %v (body=%q)", err, rec.Body.String())
	}
	return resp
}

func TestSuccessEnvelope(t *testing.T) {
	rec := httptest.NewRecorder()
	Success(rec, http.StatusCreated, "created", map[string]any{"reference": "pw_123"})

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusCreated)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	resp := decode(t, rec)
	if !resp.Status || resp.Message != "created" {
		t.Errorf("envelope = %+v, want status=true message=created", resp)
	}
	data, ok := resp.Data.(map[string]any)
	if !ok || data["reference"] != "pw_123" {
		t.Errorf("data = %v, want reference pw_123", resp.Data)
	}
}

func TestErrorEnvelopeOmitsData(t *testing.T) {
	rec := httptest.NewRecorder()
	Error(rec, http.StatusNotFound, "route not found")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	resp := decode(t, rec)
	if resp.Status {
		t.Errorf("envelope status = true, want false (%+v)", resp)
	}
	if resp.Data != nil {
		t.Errorf("data = %v, want nil for errors", resp.Data)
	}
}
