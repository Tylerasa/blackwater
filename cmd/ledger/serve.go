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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Tylerasa/blackwater/internal/corpus"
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
		messages  string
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
rejected. Skip it and any device on your LAN can push to the ledger.

--messages ~/Library/Messages/chat.db reads the SMS your iPhone forwards to
the Mac: the whole history at startup, then anything new every minute, so
nothing has to be shared by hand. It needs Full Disk Access for the app
running ledger.

serve also reloads the templates cache when the file changes (e.g. after
` + "`ledger generate`" + `) and retries the pending queue against it.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServe(cmd.Context(), cmd.OutOrStdout(), serveOpts{
				addr:      addr,
				dbPath:    dbPath,
				templates: templates,
				token:     resolveToken(tokenFlag),
				messages:  expandHome(messages),
			})
		},
	}
	cmd.Flags().StringVar(&addr, "addr", ":9090", "listen address")
	cmd.Flags().StringVar(&dbPath, "db", "", "path to SQLite ledger DB (will be created)")
	cmd.Flags().StringVar(&templates, "templates", "templates/templates.json", "path to templates cache")
	cmd.Flags().StringVar(&tokenFlag, "token", "", "shared bearer token (or set LEDGER_INGEST_TOKEN)")
	cmd.Flags().StringVar(&messages, "messages", "", "also read SMS from the Mac's Messages database, e.g. ~/Library/Messages/chat.db")
	_ = cmd.MarkFlagRequired("db")
	return cmd
}

type serveOpts struct {
	addr      string
	dbPath    string
	templates string
	token     string
	messages  string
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
		specsPath: o.templates,
		dbPath:    o.dbPath,
		db:        db,
		token:     o.token,
		log:       log.New(w, "serve ", log.LstdFlags),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", h.health)
	mux.HandleFunc("/ingest", h.ingest)
	mux.HandleFunc("/api/summary", h.summary)
	mux.HandleFunc("/api/transactions/", h.transaction)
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

	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()
	if o.messages != "" {
		fmt.Fprintf(w, "reading SMS from %s (history now, then every minute)\n", o.messages)
	}
	go h.watch(watchCtx, o.messages, time.Minute)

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
	mu        sync.RWMutex // guards specStore, which watch can swap
	specStore *spec.Store
	specsPath string // templates file to reload on change; "" disables
	dbPath    string // shown in the dashboard's pending-queue hint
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
		Specs:        h.specs().Len(),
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
	res := pipeline.IngestOne(r.Context(), h.specs(), h.db, req.Sender, req.Body, req.CapturedAt)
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

// summary returns the dashboard numbers. ?range=1m|3m|1y|all picks the
// chart range (default 1m); ?days=N asks for N daily bars instead (7–365);
// ?demo=1 returns made-up data.
func (h *ingestHandler) summary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if !h.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	opt := report.Options{Range: report.ParseRange(q.Get("range"))}
	if days, _ := strconv.Atoi(q.Get("days")); days != 0 && q.Get("range") == "" {
		opt = report.Options{Days: min(max(days, 7), 365)}
	}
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
	if abs, err := filepath.Abs(h.dbPath); err == nil {
		s.DBPath = abs
	}
	writeJSON(w, http.StatusOK, s)
}

// transaction returns GET /api/transactions/{id}: one transaction with
// its captured fields and original SMS, for the app's transaction view.
func (h *ingestHandler) transaction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if !h.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/transactions/"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if r.URL.Query().Get("demo") == "1" {
		tx, ok := report.DemoTransaction(time.Now(), id)
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, report.NewDetail(tx, ""))
		return
	}
	tx, importedAt, err := h.db.Transaction(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, report.NewDetail(tx, importedAt))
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

// ---- background work: Messages database + template reloads ----

func (h *ingestHandler) specs() *spec.Store {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.specStore
}

// watch runs until ctx ends. Every interval it reloads the templates cache
// if the file changed (retrying the pending queue against it), and, when
// messagesPath is set, ingests SMS that arrived in the Messages database
// since the last pass. The first pass reads the whole history; repeats are
// harmless because ingest skips messages it already has.
func (h *ingestHandler) watch(ctx context.Context, messagesPath string, every time.Duration) {
	specsMod := modTime(h.specsPath)
	var after int64
	var lastErr string
	for {
		if mod := modTime(h.specsPath); !mod.Equal(specsMod) {
			specsMod = mod
			h.reloadSpecs(ctx)
		}
		if messagesPath != "" {
			next, err := h.pollMessages(ctx, messagesPath, after)
			if err != nil {
				if err.Error() != lastErr { // log a persistent problem once
					h.log.Printf("messages: %v", err)
				}
				lastErr = err.Error()
			} else {
				after, lastErr = next, ""
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// pollMessages ingests SMS with a ROWID above after and returns the new
// high-water mark.
func (h *ingestHandler) pollMessages(ctx context.Context, path string, after int64) (int64, error) {
	recs, last, err := corpus.ReadMessagesAfter(path, nil, after)
	if err != nil {
		return after, err
	}
	var t tally
	for _, r := range recs {
		res := pipeline.IngestOne(ctx, h.specs(), h.db, r.Sender, r.Body, r.Date)
		if res.Outcome == pipeline.OutcomeStoreFailed {
			return after, res.Err
		}
		t.add(res.Outcome)
	}
	if len(recs) > 0 {
		h.log.Printf("messages: %d SMS read — %s", len(recs), t)
	}
	return last, nil
}

// reloadSpecs swaps in the templates file and retries the pending queue,
// so specs written by `ledger generate` apply without a restart.
func (h *ingestHandler) reloadSpecs(ctx context.Context) {
	s, err := spec.Load(h.specsPath)
	if err != nil {
		h.log.Printf("templates: reload failed, keeping the old ones: %v", err)
		return
	}
	h.mu.Lock()
	h.specStore = s
	h.mu.Unlock()
	pending, err := h.db.Pending(ctx)
	if err != nil {
		h.log.Printf("templates: reloaded %d, but reading the pending queue failed: %v", s.Len(), err)
		return
	}
	var t tally
	for _, p := range pending {
		t.add(pipeline.IngestOne(ctx, s, h.db, p.Sender, p.Body, p.CapturedAt).Outcome)
	}
	h.log.Printf("templates: reloaded %d; retried %d pending — %s", s.Len(), len(pending), t)
}

// tally counts ingest outcomes for a log line.
type tally struct{ stored, already, ignored, waiting int }

func (t *tally) add(o pipeline.Outcome) {
	switch o {
	case pipeline.OutcomeInserted:
		t.stored++
	case pipeline.OutcomeDuplicate:
		t.already++
	case pipeline.OutcomeIgnored:
		t.ignored++
	default:
		t.waiting++
	}
}

func (t tally) String() string {
	return fmt.Sprintf("%d stored, %d already stored, %d not transactions, %d waiting for a template",
		t.stored, t.already, t.ignored, t.waiting)
}

func modTime(path string) time.Time {
	if path == "" {
		return time.Time{}
	}
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// expandHome turns a leading ~/ into the home directory, for
// --messages=~/... where the shell doesn't expand it.
func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
