package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tylerasa/blackwater/internal/spec"
	"github.com/Tylerasa/blackwater/internal/store"
)

// End-to-end tests for the HTTP surface. We spin up the handler with an
// in-memory DB and a real spec store, no goroutines, no ports.

func newTestHandler(t *testing.T, token string) *ingestHandler {
	t.Helper()
	specStore := spec.NewStore()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &ingestHandler{
		specStore: specStore,
		db:        db,
		token:     token,
		log:       log.New(new(bytes.Buffer), "", 0),
	}
}

func post(t *testing.T, h *ingestHandler, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	buf, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/ingest", bytes.NewReader(buf))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ingest(rec, req)
	return rec
}

func TestIngestUnmatchedReturns200(t *testing.T) {
	h := newTestHandler(t, "")
	rec := post(t, h, ingestRequest{Sender: "MTN", Body: "hello"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: got %d want 200: %s", rec.Code, rec.Body.String())
	}
	var resp ingestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Outcome != "unmatched" {
		t.Errorf("outcome: got %q, want unmatched", resp.Outcome)
	}
	if resp.Fingerprint == "" {
		t.Error("fingerprint should be returned even when unmatched")
	}
	if n, _ := h.db.PendingCount(context.Background()); n != 1 {
		t.Errorf("unmatched message should be queued on the server, got %d pending", n)
	}
}

func TestIngestStoreFailureReturns500(t *testing.T) {
	h := newTestHandler(t, "")
	h.db.Close()
	rec := post(t, h, ingestRequest{Sender: "MTN", Body: "hello"}, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status: got %d want 500: %s", rec.Code, rec.Body.String())
	}
	var resp ingestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Outcome != "store_failed" {
		t.Errorf("outcome: got %q, want store_failed", resp.Outcome)
	}
}

func TestIngestRejectsMissingFields(t *testing.T) {
	h := newTestHandler(t, "")
	rec := post(t, h, ingestRequest{Sender: "", Body: "hi"}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestIngestTokenRequired(t *testing.T) {
	h := newTestHandler(t, "secret")

	// No auth → 401
	rec := post(t, h, ingestRequest{Sender: "MTN", Body: "hi"}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no header: got %d, want 401", rec.Code)
	}

	// Wrong token → 401
	rec = post(t, h, ingestRequest{Sender: "MTN", Body: "hi"},
		map[string]string{"Authorization": "Bearer wrong"})
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("bad token: got %d, want 401", rec.Code)
	}

	// Right token → 200
	rec = post(t, h, ingestRequest{Sender: "MTN", Body: "hi"},
		map[string]string{"Authorization": "Bearer secret"})
	if rec.Code != http.StatusOK {
		t.Errorf("good token: got %d, want 200", rec.Code)
	}
}

func TestHealthEndpoint(t *testing.T) {
	h := newTestHandler(t, "")
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	h.health(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: got %d, want 200", rec.Code)
	}
	var resp healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Status != "ok" {
		t.Errorf("status: %q", resp.Status)
	}
}

func TestIngestRejectsNonPost(t *testing.T) {
	h := newTestHandler(t, "")
	req := httptest.NewRequest(http.MethodGet, "/ingest", nil)
	rec := httptest.NewRecorder()
	h.ingest(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET on /ingest: got %d, want 405", rec.Code)
	}
}
