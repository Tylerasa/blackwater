package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Tylerasa/blackwater/internal/normalize"
	"github.com/Tylerasa/blackwater/internal/report"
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

func get(t *testing.T, h http.HandlerFunc, target string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestSummaryEndpoint(t *testing.T) {
	h := newTestHandler(t, "")
	if _, err := h.db.Insert(context.Background(), store.MessageHash("MobileMoney", "x"), normalize.Transaction{
		Fingerprint: "fp", Sender: "MobileMoney", Direction: spec.DirectionDebit,
		Amount: 5_000, Fee: 38, Balance: 33_136, Currency: "GHS", Timestamp: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	rec := get(t, h.summary, "/api/summary?days=14", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: got %d: %s", rec.Code, rec.Body.String())
	}
	var s report.Summary
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.Sample || s.Balance == nil || *s.Balance != 33_136 || len(s.Days) != 14 || len(s.Recent) != 1 {
		t.Errorf("summary from the DB: sample=%v balance=%v days=%d recent=%d", s.Sample, s.Balance, len(s.Days), len(s.Recent))
	}

	rec = get(t, h.summary, "/api/summary?demo=1", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if !s.Sample || len(s.Accounts) == 0 {
		t.Errorf("demo=1 should return sample data with accounts: sample=%v accounts=%d", s.Sample, len(s.Accounts))
	}
}

func TestSummaryNeedsTokenButPageDoesNot(t *testing.T) {
	h := newTestHandler(t, "secret")
	if rec := get(t, h.summary, "/api/summary", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("summary without token: got %d, want 401", rec.Code)
	}
	if rec := get(t, h.summary, "/api/summary", map[string]string{"Authorization": "Bearer secret"}); rec.Code != http.StatusOK {
		t.Errorf("summary with token: got %d, want 200", rec.Code)
	}
	// The page holds no data, so it loads without the token.
	rec := get(t, h.dashboard, "/", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "/api/summary") {
		t.Errorf("dashboard page: got %d", rec.Code)
	}
	if rec := get(t, h.dashboard, "/elsewhere", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown path: got %d, want 404", rec.Code)
	}
}
