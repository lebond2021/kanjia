// Package httpapi is kanjia's HTTP surface: a small method-aware router, JSON
// helpers and bearer-token auth. Handlers stay thin; domain logic lives in the
// packages they call.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"kanjia/internal/store"
)

// statusClientClosed is nginx's 499: the client went away before we answered.
const statusClientClosed = 499

// errorBody is the shape of every failure response.
type errorBody struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
}

// apiError carries an HTTP status and a stable machine code.
type apiError struct {
	Status int
	Code   string
	Msg    string
}

func (e apiError) Error() string { return e.Msg }

func errBadRequest(msg string) apiError {
	return apiError{Status: http.StatusBadRequest, Code: "bad_request", Msg: msg}
}

func errUnauthorized(msg string) apiError {
	return apiError{Status: http.StatusUnauthorized, Code: "unauthorized", Msg: msg}
}

func errForbidden(msg string) apiError {
	return apiError{Status: http.StatusForbidden, Code: "forbidden", Msg: msg}
}

func errNotFound(msg string) apiError {
	return apiError{Status: http.StatusNotFound, Code: "not_found", Msg: msg}
}

func errConflict(msg string) apiError {
	return apiError{Status: http.StatusConflict, Code: "conflict", Msg: msg}
}

// errBadGateway reports a failure that came from something outside this
// process: a camera, an ONVIF device, an upstream server.
func errBadGateway(msg string) apiError {
	return apiError{Status: http.StatusBadGateway, Code: "bad_gateway", Msg: msg}
}

// writeJSON writes v as JSON with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// writeErr maps err to a JSON body and records the cause for the access log.
func writeErr(w http.ResponseWriter, err error) {
	if sr, ok := w.(interface{ SetError(error) }); ok {
		sr.SetError(err)
	}
	var ae apiError
	if errors.As(err, &ae) {
		writeJSON(w, ae.Status, errorBody{Error: ae.Msg, Code: ae.Code})
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "not found", Code: "not_found"})
		return
	}
	// Transient SQLite contention and shutdown writes are retryable, not a bug:
	// 503 tells the client to come back instead of showing "internal error".
	if errors.Is(err, store.ErrBusy) || errors.Is(err, store.ErrClosing) {
		w.Header().Set("Retry-After", "2")
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "busy, retry shortly", Code: "busy"})
		return
	}
	// The client hung up mid-query (page navigation, MSE stream closed). The
	// work is not broken, nobody is listening, and a 500 here is noise in the
	// logs — 499 says "client closed request" and stays out of the error count.
	if errors.Is(err, context.Canceled) {
		writeJSON(w, statusClientClosed, errorBody{Error: "client closed request", Code: "canceled"})
		return
	}
	writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal error", Code: "internal"})
}

// decodeJSON reads a JSON body with a size cap and rejects unknown fields.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return errBadRequest("empty body")
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errBadRequest("invalid json: " + err.Error())
	}
	return nil
}
