package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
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
		owner     string
	)
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Keep the ledger up to date and serve the dashboard",
		Long: `serve runs the dashboard, its API and POST /ingest (for the iOS Share
Extension), all through the same fingerprint/spec/normalize/store pipeline
as ` + "`ledger ingest`" + `.

Bind address defaults to :9090 on all interfaces so <hostname>.local
resolves from the phone on the same Wi-Fi. Ctrl-C to stop.

An access token protects the API and /ingest: requests need an
Authorization: Bearer <token> header. On its first run serve makes one,
keeps it in the ledger and prints it, with a link that hands it to a
browser; enter it in the iPhone app too. --token or LEDGER_INGEST_TOKEN
chooses your own. A server only this Mac can reach (--addr
127.0.0.1:9090) needs none.

--messages ~/Library/Messages/chat.db reads the SMS your iPhone forwards to
the Mac: the whole history at startup, then anything new every minute, so
nothing has to be shared by hand. It needs Full Disk Access for the app
running ledger.

serve also reloads the templates cache when the file changes (e.g. after
` + "`ledger generate`" + `) and retries the pending queue against it.

--owner "Your Full Name" (or LEDGER_OWNER) lets the dashboard recognise
payments to and from you as transfers between your own accounts, so they
aren't counted as spending and income. Without it, transfers are still
found by pairing: the same amount leaving one account and reaching another
within 30 minutes.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServe(cmd.Context(), cmd.OutOrStdout(), serveOpts{
				addr:      addr,
				dbPath:    dbPath,
				templates: templates,
				token:     resolveToken(tokenFlag),
				messages:  expandHome(messages),
				owner:     report.ParseOwner(firstNonEmpty(owner, os.Getenv("LEDGER_OWNER"))),
			})
		},
	}
	cmd.Flags().StringVar(&addr, "addr", ":9090", "listen address")
	cmd.Flags().StringVar(&dbPath, "db", "", "path to SQLite ledger DB (will be created)")
	cmd.Flags().StringVar(&templates, "templates", "templates/templates.json", "path to templates cache")
	cmd.Flags().StringVar(&tokenFlag, "token", "", "access token to require (or set LEDGER_INGEST_TOKEN); by default one is made and kept in the ledger")
	cmd.Flags().StringVar(&messages, "messages", "", "also read SMS from the Mac's Messages database, e.g. ~/Library/Messages/chat.db")
	cmd.Flags().StringVar(&owner, "owner", "", "your full name, to recognise transfers between your own accounts (or set LEDGER_OWNER)")
	_ = cmd.MarkFlagRequired("db")
	return cmd
}

type serveOpts struct {
	addr      string
	dbPath    string
	templates string
	token     string
	messages  string
	owner     report.Owner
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
	token, source, err := accessToken(ctx, db, o.addr, o.token)
	if err != nil {
		return err
	}

	h := &ingestHandler{
		specStore: specStore,
		specsPath: o.templates,
		dbPath:    o.dbPath,
		owner:     o.owner,
		db:        db,
		token:     token,
		log:       log.New(w, "serve ", log.LstdFlags),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", h.health)
	mux.HandleFunc("/ingest", h.ingest)
	mux.HandleFunc("/api/summary", h.summary)
	mux.HandleFunc("/api/transactions", h.transactions)
	mux.HandleFunc("/api/transactions/", h.transaction)
	mux.HandleFunc("/", h.dashboard)

	srv := &http.Server{
		Addr:              o.addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
	}

	fmt.Fprintf(w, "listening on %s (db=%s, specs=%d)\n", o.addr, o.dbPath, specStore.Len())
	printAccess(w, o.addr, token, source)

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

// tokenSetting is where the ledger keeps the token serve made.
const tokenSetting = "serve.token"

// accessToken decides the token the API and /ingest require. One given
// with --token or LEDGER_INGEST_TOKEN wins. A server only this Mac can
// reach may run without one. Any other uses the token kept in the ledger,
// made on its first run, so devices stay signed in across restarts.
// source says which of these happened: given, none, saved or new.
func accessToken(ctx context.Context, db *store.Store, addr, given string) (token, source string, err error) {
	switch {
	case given != "":
		return given, "given", nil
	case isLoopback(addr):
		return "", "none", nil
	}
	if token, err = db.Setting(ctx, tokenSetting); err != nil || token != "" {
		return token, "saved", err
	}
	token, err = db.SetSettingOnce(ctx, tokenSetting, rand.Text())
	return token, "new", err
}

// isLoopback reports whether addr only accepts connections from this Mac.
// An empty host (":9090") listens on every interface.
func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// printAccess tells the user where to open the dashboard and, when there
// is a token, how to give it to each device.
func printAccess(w io.Writer, addr, token, source string) {
	if source == "none" {
		fmt.Fprintf(w, "only this Mac can connect, so no token is needed: http://%s\n", addr)
		return
	}
	base := "http://" + macHostname()
	if _, port, err := net.SplitHostPort(addr); err == nil {
		base += ":" + port
	}
	fmt.Fprintf(w, "reachable from iOS via %s (mDNS)\n", base)
	switch source {
	case "new":
		fmt.Fprintf(w, "access token: %s (made now and kept in the ledger)\n", token)
	case "saved":
		fmt.Fprintf(w, "access token: %s (kept in the ledger)\n", token)
	default:
		fmt.Fprintln(w, "access token: from --token or LEDGER_INGEST_TOKEN")
	}
	fmt.Fprintf(w, "dashboard: open %s/#token=%s once on each device;\n", base, token)
	fmt.Fprintln(w, "  in the BlackWater app, enter the address and token under ⋯ → Mac server…")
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
	specsPath string       // templates file to reload on change; "" disables
	dbPath    string       // shown in the dashboard's pending-queue hint
	owner     report.Owner // recognises transfers between the owner's accounts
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
	// Authorized says whether the API would accept this request's token,
	// so the iPhone app can check its token without reading any data.
	Authorized bool `json:"authorized"`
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
		Authorized:   h.authorized(r),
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
	opt := report.Options{Range: report.ParseRange(q.Get("range")), Owner: h.owner}
	if days, _ := strconv.Atoi(q.Get("days")); days != 0 && q.Get("range") == "" {
		opt = report.Options{Days: min(max(days, 7), 365), Owner: h.owner}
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

// transactions returns GET /api/transactions: one page of transactions,
// newest first, filtered to a dashboard group. Query: from, to
// (YYYY-MM-DD), account (account ID), kind (out|in|fees|moved), offset,
// limit; demo=1 lists the sample data.
func (h *ingestHandler) transactions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if !h.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	f := report.ListFilter{
		From: q.Get("from"), To: q.Get("to"), Account: q.Get("account"), Kind: q.Get("kind"),
		Offset: max(offset, 0), Limit: limit,
	}
	now := time.Now()
	if q.Get("demo") == "1" {
		writeJSON(w, http.StatusOK, report.BuildList(report.Demo(now), now, report.Owner{}, f))
		return
	}
	txs, err := h.db.Transactions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, report.BuildList(txs, now, h.owner, f))
}

// transaction serves /api/transactions/{id}. GET returns one transaction
// with its captured fields, original SMS and transfer/duplicate status, for
// the app's transaction view. POST {"excluded": true|false} records whether
// the owner wants it left out of every total (e.g. a duplicate SMS).
func (h *ingestHandler) transaction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "GET or POST only", http.StatusMethodNotAllowed)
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
		writeJSON(w, http.StatusOK, report.NewDetail(tx, "", report.ClassOf(report.Demo(time.Now()), report.Owner{}, id)))
		return
	}
	if r.Method == http.MethodPost {
		var body struct {
			Excluded *bool `json:"excluded"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil || body.Excluded == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": `send {"excluded": true} or {"excluded": false}`})
			return
		}
		if err := h.db.SetExcluded(r.Context(), id, *body.Excluded); errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		} else if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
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
	all, err := h.db.Transactions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, report.NewDetail(tx, importedAt, report.ClassOf(all, h.owner, id)))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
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
	return subtle.ConstantTimeCompare([]byte(auth[len(prefix):]), []byte(h.token)) == 1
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
