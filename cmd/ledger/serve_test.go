package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Tylerasa/blackwater/internal/fingerprint"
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
		dbPath:    "ledger.db",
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
	rec := post(t, h, ingestRequest{Sender: "MobileMoney", Body: "Payment of GHS 5.00 to JOHN DOE."}, nil)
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
	if !filepath.IsAbs(s.DBPath) {
		t.Errorf("summary should name the ledger file for the pending-queue hint, got %q", s.DBPath)
	}

	rec = get(t, h.summary, "/api/summary?range=1y", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.Range != report.Range1Y || s.Bucket != "week" || len(s.Days) != 52 {
		t.Errorf("range=1y: got range %q, bucket %q, %d bars; want 1y, week, 52", s.Range, s.Bucket, len(s.Days))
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

func TestWatchPicksUpMessagesAndNewTemplates(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	const body = "Payment for GHS 3.00 to JOHN DOE. Transaction Id: 50000000001."

	// A minimal Messages database holding one MoMo SMS (older macOS
	// versions keep the text in the plain `text` column).
	chat := filepath.Join(dir, "chat.db")
	cdb, err := sql.Open("sqlite", chat)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE handle (ROWID INTEGER PRIMARY KEY, id TEXT)`,
		`CREATE TABLE message (ROWID INTEGER PRIMARY KEY, text TEXT, attributedBody BLOB,
		  handle_id INTEGER, date INTEGER, is_from_me INTEGER, service TEXT)`,
		`INSERT INTO handle VALUES (1, 'MobileMoney')`,
		`INSERT INTO message (text, handle_id, date, is_from_me, service) VALUES ('` + body + `', 1, 786000000000000000, 0, 'SMS')`,
	} {
		if _, err := cdb.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	cdb.Close()

	h := newTestHandler(t, "")
	h.specsPath = filepath.Join(dir, "templates.json")

	after, err := h.pollMessages(ctx, chat, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := h.db.PendingCount(ctx); n != 1 || after == 0 {
		t.Fatalf("with no template the SMS should wait in the queue: pending %d, after %d", n, after)
	}
	if again, _ := h.pollMessages(ctx, chat, after); again != after {
		t.Errorf("a second pass with nothing new should keep the mark: %d -> %d", after, again)
	}

	fp, _ := fingerprint.Fingerprint("MobileMoney", body)
	specs := spec.NewStore()
	specs.Put(spec.Spec{
		Fingerprint: fp, Sender: "MobileMoney", Direction: spec.DirectionDebit, Version: 1,
		Pattern: `^Payment for GHS (?P<amount>[0-9.]+) to (?P<counterparty>.+?)\. Transaction Id: (?P<reference>\d+)\.$`,
		Fields: map[string]spec.Field{
			"amount": {Kind: spec.KindAmount}, "counterparty": {Kind: spec.KindCounterparty}, "reference": {Kind: spec.KindReference},
		},
	})
	if err := specs.Save(h.specsPath); err != nil {
		t.Fatal(err)
	}
	h.reloadSpecs(ctx)

	if h.specs().Len() != 1 {
		t.Errorf("templates should be reloaded, have %d", h.specs().Len())
	}
	if n, _ := h.db.Count(ctx); n != 1 {
		t.Errorf("the queued SMS should be stored once its template exists, transactions = %d", n)
	}
	if n, _ := h.db.PendingCount(ctx); n != 0 {
		t.Errorf("pending should be empty, got %d", n)
	}
}

func TestTransactionEndpoint(t *testing.T) {
	h := newTestHandler(t, "secret")
	auth := map[string]string{"Authorization": "Bearer secret"}
	r, err := h.db.Insert(context.Background(), store.MessageHash("MobileMoney", "x"), normalize.Transaction{
		Fingerprint: "fp", Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: 5_000, Fee: 38,
		Currency: "GHS", Counterparty: "JOHN DOE", Body: "Payment made for GHS 50.00 to JOHN DOE.",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/transactions/" + strconv.FormatInt(r.ID, 10)
	if rec := get(t, h.transaction, path, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("without token: got %d, want 401", rec.Code)
	}
	rec := get(t, h.transaction, path, auth)
	var d report.Detail
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if d.ID != r.ID || d.Total != 5_038 || d.Body == "" || d.Counterparty != "JOHN DOE" {
		t.Errorf("detail: %+v", d)
	}
	for _, p := range []string{"/api/transactions/999", "/api/transactions/abc"} {
		if rec := get(t, h.transaction, p, auth); rec.Code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", p, rec.Code)
		}
	}
	if rec := get(t, h.transaction, "/api/transactions/1?demo=1", auth); rec.Code != http.StatusOK {
		t.Errorf("demo transaction: got %d", rec.Code)
	}
}

func TestExcludeTransaction(t *testing.T) {
	h := newTestHandler(t, "")
	r, err := h.db.Insert(context.Background(), store.MessageHash("MobileMoney", "y"), normalize.Transaction{
		Fingerprint: "fp", Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: 1_000, Currency: "GHS",
		Timestamp: time.Now().Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/transactions/" + strconv.FormatInt(r.ID, 10)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"excluded": true}`))
	rec := httptest.NewRecorder()
	h.transaction(rec, req)
	var d report.Detail
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || rec.Code != http.StatusOK || !d.Excluded {
		t.Fatalf("exclude: status %d, %+v", rec.Code, d)
	}
	var s report.Summary
	if err := json.Unmarshal(get(t, h.summary, "/api/summary", nil).Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if s.Period.Out != 0 || !s.Recent[0].Excluded {
		t.Errorf("an excluded transaction must leave the totals but stay listed: out %d, %+v", s.Period.Out, s.Recent[0])
	}
	// Counting it again also confirms it, so it's never flagged as a duplicate.
	back := httptest.NewRecorder()
	h.transaction(back, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"excluded": false}`)))
	if tx, _, err := h.db.Transaction(context.Background(), r.ID); err != nil || tx.Excluded || !tx.Confirmed {
		t.Errorf("count again: %+v %v", tx, err)
	}
	bad := httptest.NewRecorder()
	h.transaction(bad, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`)))
	if bad.Code != http.StatusBadRequest {
		t.Errorf("missing field: got %d, want 400", bad.Code)
	}
}

func TestTransactionsListEndpoint(t *testing.T) {
	h := newTestHandler(t, "")
	for i, amt := range []int64{1_000, 2_000, 3_000} {
		if _, err := h.db.Insert(context.Background(), store.MessageHash("MobileMoney", strconv.Itoa(i)), normalize.Transaction{
			Fingerprint: "fp", Sender: "MobileMoney", Direction: spec.DirectionDebit, Amount: amt, Currency: "GHS",
			Timestamp: time.Now().Add(-time.Duration(i+1) * time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
	}
	var l report.List
	rec := get(t, h.transactions, "/api/transactions?kind=out&limit=2", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if l.Count != 3 || len(l.Items) != 2 || l.Next != 2 || l.Totals.Out != 6_000 || l.Items[0].Amount != 1_000 {
		t.Errorf("list: %+v", l)
	}
	if rec := get(t, h.transactions, "/api/transactions?demo=1", nil); rec.Code != http.StatusOK {
		t.Errorf("demo list: %d", rec.Code)
	}
}

func TestIsLoopback(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:9090": true,
		"localhost:9090": true,
		"[::1]:9090":     true,
		":9090":          false, // every interface
		"0.0.0.0:9090":   false,
		"192.168.1.5:90": false,
		"my-mac.local:1": false,
		"garbage":        false,
	} {
		if got := isLoopback(addr); got != want {
			t.Errorf("isLoopback(%q) = %v, want %v", addr, got, want)
		}
	}
}

// A server the phone can reach always has a token: the one given, or one
// made on the first run and kept in the ledger for the next.
func TestAccessToken(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if tok, src, err := accessToken(ctx, db, "127.0.0.1:9090", ""); err != nil || tok != "" || src != "none" {
		t.Errorf("loopback: got %q, %q, %v; want no token", tok, src, err)
	}
	first, src, err := accessToken(ctx, db, ":9090", "")
	if err != nil || len(first) < 20 || src != "new" {
		t.Fatalf("first run: got %q, %q, %v; want a new token", first, src, err)
	}
	again, src, err := accessToken(ctx, db, ":9090", "")
	if err != nil || again != first || src != "saved" {
		t.Errorf("second run: got %q, %q, %v; want %q kept", again, src, err, first)
	}
	if tok, src, _ := accessToken(ctx, db, ":9090", "mine"); tok != "mine" || src != "given" {
		t.Errorf("given token: got %q, %q", tok, src)
	}
	if tok, _, _ := accessToken(ctx, db, "127.0.0.1:9090", "mine"); tok != "mine" {
		t.Errorf("a given token applies on loopback too, got %q", tok)
	}
}

func TestPrintAccess(t *testing.T) {
	var b strings.Builder
	printAccess(&b, "192.168.1.5:9090", "TOK", "new")
	out := b.String()
	for _, want := range []string{".local:9090 (mDNS)", "access token: TOK (made now", ".local:9090/#token=TOK once"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "192.168") {
		t.Errorf("the phone address should use the Mac's name, got:\n%s", out)
	}
	b.Reset()
	printAccess(&b, "127.0.0.1:9090", "", "none")
	if !strings.Contains(b.String(), "no token is needed: http://127.0.0.1:9090") {
		t.Errorf("loopback output:\n%s", b.String())
	}
}

func TestAuthorized(t *testing.T) {
	h := &ingestHandler{token: "secret"}
	for header, want := range map[string]bool{
		"Bearer secret":  true,
		"Bearer secret2": false,
		"Bearer secre":   false,
		"secret":         false,
		"":               false,
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/summary", nil)
		if header != "" {
			r.Header.Set("Authorization", header)
		}
		if got := h.authorized(r); got != want {
			t.Errorf("Authorization %q: got %v, want %v", header, got, want)
		}
	}
	if !(&ingestHandler{}).authorized(httptest.NewRequest(http.MethodGet, "/", nil)) {
		t.Error("no token configured should allow every request")
	}
}

// /health stays open but says whether the request's token would be
// accepted, which is how the iPhone app's Save & Test checks the token.
func TestHealthReportsWhetherTheTokenWorks(t *testing.T) {
	authorized := func(h *ingestHandler, headers map[string]string) bool {
		t.Helper()
		rec := get(t, h.health, "/health", headers)
		if rec.Code != http.StatusOK {
			t.Fatalf("health: got %d, want 200 with or without a token", rec.Code)
		}
		var resp healthResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.Authorized
	}
	h := newTestHandler(t, "secret")
	if authorized(h, nil) {
		t.Error("no token: reported authorized")
	}
	if authorized(h, map[string]string{"Authorization": "Bearer wrong"}) {
		t.Error("wrong token: reported authorized")
	}
	if !authorized(h, map[string]string{"Authorization": "Bearer secret"}) {
		t.Error("right token: reported unauthorized")
	}
	if !authorized(newTestHandler(t, ""), nil) {
		t.Error("server without a token: reported unauthorized")
	}
}
