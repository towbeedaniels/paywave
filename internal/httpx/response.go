// Package httpx owns the JSON response envelope shared by every Paywave API
// response: {"status": bool, "message": string, "data": …} — the shape
// Nigerian merchants already know from Paystack/Flutterwave.
package httpx

import (
	"encoding/json"
	"net/http"
)

// Response is the standard Paywave API envelope.
type Response struct {
	Status  bool   `json:"status"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Write serialises the envelope with the given HTTP status code. The body is
// marshalled before headers are written so a marshal failure can still become
// a clean 500 instead of a truncated 200.
func Write(w http.ResponseWriter, statusCode int, ok bool, message string, data any) {
	body, err := json.Marshal(Response{Status: ok, Message: message, Data: data})
	if err != nil {
		statusCode = http.StatusInternalServerError
		ok = false
		message = "internal server error"
		data = nil
		body, _ = json.Marshal(Response{Status: ok, Message: message})
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_, _ = w.Write(body)
}

// Success writes a 2xx envelope (status:true) with a data payload.
func Success(w http.ResponseWriter, statusCode int, message string, data any) {
	Write(w, statusCode, true, message, data)
}

// Error writes a non-2xx envelope (status:false) without a data payload.
// Messages passed here are merchant-safe: never include internal error text.
func Error(w http.ResponseWriter, statusCode int, message string) {
	Write(w, statusCode, false, message, nil)
}
