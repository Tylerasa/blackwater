package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Tylerasa/blackwater/internal/pipeline"
	"github.com/Tylerasa/blackwater/internal/report"
	"github.com/Tylerasa/blackwater/internal/spec"
	"github.com/Tylerasa/blackwater/internal/store"
	"github.com/spf13/cobra"
)

func newServeCmd() *cobra.Command {
	var (
		addr      string
		dbPath    string
		templates string
		tokenFlag string
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run an HTTP endpoint that ingests one SMS per POST",
		Long: `serve exists so the iOS Share Extension can POST each shared SMS to the
Mac in real time (no iCloud sync latency). It's a minimal loopback: one
POST /ingest per message, the same fingerprint/spec/normalize/store
pipeline used by ` + "`ledger ingest`" + `.

Bind address defaults to :9090 on all interfaces so <hostname>.local
resolves from the phone on the same Wi-Fi. Ctrl-C to stop.

Optional bearer token via --token or LEDGER_INGEST_TOKEN env — when set,
requests without a matching Authorization: Bearer <token> header are
rejected. Skip it and any device on your LAN can push to the ledger.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServe(cmd.Context(), cmd.OutOrStdout(), serveOpts{
				addr:      addr,
				dbPath:    dbPath,
				templates: templates,
				token:     resolveToken(tokenFlag),
			})
		},
	}
	cmd.Flags().StringVar(&addr, "addr", ":9090", "listen address")
	cmd.Flags().StringVar(&dbPath, "db", "", "path to SQLite ledger DB (will be created)")
	cmd.Flags().StringVar(&templates, "templates", "templates/templates.json", "path to templates cache")
	cmd.Flags().StringVar(&tokenFlag, "token", "", "shared bearer token (or set LEDGER_INGEST_TOKEN)")
	_ = cmd.MarkFlagRequired("db")
	return cmd
}

type serveOpts struct {
	addr      string
	dbPath    string
	templates string
	token     string
}

func resolveToken(flag string) string {
	if flag != "" {
		return flag
	}
	return os.Getenv("LEDGER_INGEST_TOKEN")
}

func runServe(ctx context.Context, w io.Writer, o serveOpts) error {
	if ctx == nil {
		ctx = context.Background()
	}
	specStore, err := spec.Load(o.templates)
	if err != nil {
		return err
	}
	if specStore.Len() == 0 {
		return fmt.Errorf("no cached specs; run `ledger generate --input <dump>` first")
	}
	db, err := store.Open(o.dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	h := &ingestHandler{
		specStore: specStore,
		db:        db,
		token:     o.token,
		log:       log.New(w, "serve ", log.LstdFlags),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", h.health)
	mux.HandleFunc("/ingest", h.ingest)
	mux.HandleFunc("/api/summary", h.summary)
	mux.HandleFunc("/", h.dashboard)

	srv := &http.Server{
		Addr:              o.addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
	}

	fmt.Fprintf(w, "listening on %s (db=%s, specs=%d, token=%s)\n",
		o.addr, o.dbPath, specStore.Len(), tokenState(o.token))
	fmt.Fprintf(w, "reachable from iOS via http://%s%s (mDNS)\n", macHostname(), o.addr)
	fmt.Fprintf(w, "dashboard: open that address in Safari or the BlackWater app\n")

	// graceful shutdown on Ctrl-C / SIGTERM
	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	select {
	case sig := <-shutdown:
		fmt.Fprintf(w, "\nreceived %s, shutting down...\n", sig)
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			return err
		}
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func tokenState(t string) string {
	if t == "" {
		return "OFF (all LAN clients can POST — set LEDGER_INGEST_TOKEN to lock)"
	}
	return "on"
}

func macHostname() string {
	if h, err := os.Hostname(); err == nil {
		if !strings.HasSuffix(h, ".local") {
			return h + ".local"
		}
		return h
	}
	return "your-mac.local"
}

// ---- handlers ----

type ingestHandler struct {
	specStore *spec.Store
	db        *store.Store
	token     string
	log       *log.Logger
}

type ingestRequest struct {
	Sender     string `json:"sender"`
	Body       string `json:"body"`
	CapturedAt string `json:"capturedAt,omitempty"`
}

type ingestResponse struct {
	Outcome     string `json:"outcome"`
	Fingerprint string `json:"fingerprint,omitempty"`
	RowID       int64  `json:"rowId,omitempty"`
	Direction   string `json:"direction,omitempty"`
	Skeleton    string `json:"skeleton,omitempty"`
	Error       string `json:"error,omitempty"`
}

type healthResponse struct {
	Status       string `json:"status"`
	Specs        int    `json:"specs"`
	Transactions int    `json:"transactions"`
}

func (h *ingestHandler) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	count, _ := h.db.Count(r.Context())
	writeJSON(w, http.StatusOK, healthResponse{
		Status:       "ok",
		Specs:        h.specStore.Len(),
		Transactions: count,
	})
}

func (h *ingestHandler) ingest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !h.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req ingestRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, ingestResponse{Error: fmt.Sprintf("decode: %v", err)})
		return
	}
	if req.Sender == "" || req.Body == "" {
		writeJSON(w, http.StatusBadRequest, ingestResponse{Error: "sender and body required"})
		return
	}
	res := pipeline.IngestOne(r.Context(), h.specStore, h.db, req.Sender, req.Body, req.CapturedAt)
	// Log the skeleton (PII-free by design), never the raw body.
	h.log.Printf("%s fp=%s sender=%s", res.Outcome, safePrefix(res.Fingerprint, 10), req.Sender)

	status := http.StatusOK
	resp := ingestResponse{
		Outcome:     res.Outcome.String(),
		Fingerprint: res.Fingerprint,
		Skeleton:    res.Skeleton,
	}
	if res.Err != nil {
		resp.Error = res.Err.Error()
		// execute/normalize failures are about the message (it is kept in
		// the pending queue); a store failure means the DB is broken.
		status = http.StatusUnprocessableEntity
		if res.Outcome == pipeline.OutcomeStoreFailed {
			status = http.StatusInternalServerError
		}
	}
	if res.Outcome == pipeline.OutcomeInserted {
		resp.RowID = res.RowID
		resp.Direction = string(res.Direction)
	}
	writeJSON(w, status, resp)
}

//go:embed web/index.html
var dashboardHTML []byte

// dashboard serves the web dashboard. The page holds no data itself; it
// reads /api/summary, so it is served without the token.
func (h *ingestHandler) dashboard(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(dashboardHTML)
}

// summary returns the dashboard numbers. ?days=N sets the number of chart
// bars (7–365, default 40); ?demo=1 returns made-up data instead.
func (h *ingestHandler) summary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if !h.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days != 0 {
		days = min(max(days, 7), 365)
	}
	opt := report.Options{Days: days}
	now := time.Now()
	if r.URL.Query().Get("demo") == "1" {
		s := report.Build(report.Demo(now), now, opt)
		s.Sample = true
		writeJSON(w, http.StatusOK, s)
		return
	}
	txs, err := h.db.Transactions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s := report.Build(txs, now, opt)
	s.Pending, _ = h.db.PendingCount(r.Context())
	writeJSON(w, http.StatusOK, s)
}

func (h *ingestHandler) authorized(r *http.Request) bool {
	if h.token == "" {
		return true
	}
	auth := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(auth, prefix) {
		return false
	}
	return subtleCompare(auth[len(prefix):], h.token)
}

func subtleCompare(a, b string) bool {
	// Non-timing-safe is fine for a POC on a LAN, but the ceremony is cheap.
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := 0; i < len(a); i++ {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func safePrefix(s string, n int) string {
	if len(s) < n {
		return s
	}
	return s[:n]
}
