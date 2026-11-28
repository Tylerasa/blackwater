# blackwater

Offline-first expense tracker that turns Ghanaian mobile-money and bank SMS
into a structured transaction ledger. Milestone 1 covers the parsing
foundation: a fingerprinter and a diagnostic CLI. LLM-driven spec
generation, Postgres storage, and the Android client land in later
milestones.

## Design in one paragraph

The design deliberately avoids calling an LLM per message. Each SMS is
normalised into a **fingerprint** — variable tokens (amounts, phone numbers,
transaction IDs, names, dates, times) are masked and the remaining
"skeleton" is SHA-256 hashed. Two messages from the same bank template
produce the same fingerprint. That hash keys a cached parsing **Spec** — a
declarative regex with named capture groups. At runtime, parsing is pure
Go, deterministic, and never leaks message bodies. The LLM only ever sees
skeletons (no PII) and only for fingerprints not yet in the cache.

## Packages

```
cmd/ledger/            cobra CLI (analyse, parse, generate, export, ingest, sum, serve)
internal/fingerprint/  masking + hashing (heart of the design)
internal/corpus/       streaming XML + text + JSON-dir dump readers
internal/spec/         Spec type, Execute, Validate, JSON store, LLM Generate
internal/normalize/    raw captures → canonical Transaction shape
internal/store/        SQLite persistence with idempotent inserts
internal/pipeline/     shared ingest chain used by `ingest` + `serve`
internal/report/       dashboard numbers (balances, daily series, totals) + sample data
internal/group/        stub, milestone 4 (dedupe across paired SMS)
ios/                   iOS Share Extension + container app (see ios/README.md)
templates/             templates.json (community-contributed cache)
testdata/              synthetic fixtures — never real SMS
```

## Usage

```sh
# see how many distinct templates your dump contains
ledger analyse --input dump.xml

# ask Claude to write a parsing spec for every unseen fingerprint (uses your Claude Code login)
ledger generate --input dump.xml

# run cached specs, list matches + unmatched fingerprints
ledger parse --input dump.xml

# export the normalised ledger as CSV for a spreadsheet
ledger export --input dump.xml --output ledger.csv

# persist to a local SQLite ledger DB (idempotent — safe to re-run)
ledger ingest --input dump.xml --db ledger.db

# messages no spec could parse wait in the DB's pending queue;
# write specs for them, then retry the queue
ledger generate --db ledger.db
ledger ingest --pending --db ledger.db

# per-direction totals, optionally bounded by date
ledger sum --db ledger.db
ledger sum --db ledger.db --since 2025-02-01 --until 2025-02-28

# start the LAN HTTP endpoint the iOS Share Extension POSTs into;
# it also serves the dashboard at the same address
ledger serve --db ledger.db --addr :9090
# reachable from iOS as http://<hostname>.local:9090 (mDNS)

# iPhone users with Text Message Forwarding: read the SMS the Mac already
# has — the whole history now, then new ones every minute
ledger serve --db ledger.db --messages ~/Library/Messages/chat.db

# after a fingerprint-rule change, re-file cached specs under the new keys
ledger rekey --input ~/Library/Messages/chat.db

# override the sender allowlist
ledger analyse --input dump.xml --allowlist MobileMoney,Ecobank
```

Every `--input` auto-detects its format:
- **SMS Backup & Restore XML** — `<smses><sms address=... body=... /></smses>`
- **Plain-text 3-line-block** — date line / sender / body / blank
- **macOS Messages database** — `~/Library/Messages/chat.db`
- **A folder of JSON files** — `{"sender", "body", "capturedAt"}` per file

The `analyse` command is the diagnostic view. It groups messages by
fingerprint, sorts by frequency, shows whether each has a cached Spec, and
reports coverage. Use it to decide which templates are worth writing Specs
for (highest count = biggest payoff).

## Generating specs with Claude

`ledger generate` is the only command that touches the network. It walks
your dump, finds every fingerprint not yet in `templates/templates.json`,
picks one sample body per fingerprint, and asks Claude to produce a
regex-based Spec. The Spec is validated against the sample locally — if the
regex doesn't compile, doesn't match, or misses required fields, the tool
retries with the error fed back to the model. Only validated Specs are
cached.

**How it reaches Claude.** By default, through the
[Claude Code](https://claude.com/claude-code) CLI on your machine
(`claude -p`), on the Claude plan you're logged in with — no API key
needed, usage counts against your plan's limits. Each call runs with no
tools, no MCP servers and no settings or hooks, so Claude Code can only
answer, not touch files. To use the API with a key instead:

```sh
export LEDGER_LLM=api                 # or pass --llm api
export ANTHROPIC_API_KEY=sk-ant-...
```

Either way the model runs on Anthropic's servers. Data-use terms differ:
API traffic isn't used for model training by default; on a Claude plan,
that depends on the training setting in your claude.ai privacy settings.

```sh
# generate for every unseen fingerprint, tallest-frequency first
ledger generate --input dump.xml

# just try the top 5 templates (cost control)
ledger generate --input dump.xml --limit 5

# try one specific fingerprint (hash prefix works)
ledger generate --input dump.xml --fingerprint e4afd3

# see what it would do without persisting
ledger generate --input dump.xml --dry-run

# only fix cached specs that miss some messages of their own template
ledger generate --input dump.xml --refit-only

# skip the pre-flight confirmation
ledger generate --input dump.xml --yes
```

**What gets a spec.** A message with no amount at all (codes, notices,
greetings) can't move money, so it never waits for a spec: `ingest` and
`serve` count it as "not a transaction" and `generate` skips its shape.
Before asking Claude for a new shape, `generate` checks whether a cached
spec from the same sender already fits it — the same Ecobank credit with a
different payer line, say — and reuses it without a request. `--limit`
counts Claude requests, so reuses don't use it up.

**Model.** Defaults to `claude-haiku-4-5-20251001` — fast, cheap (~$1/$5
per Mtok), and easily strong enough for regex generation. Override with
`LEDGER_MODEL=claude-sonnet-4-6` if a template resists Haiku.

**Cost.** One Claude request per unseen fingerprint (plus retries —
worst-case 3). Through the API, a 25-template dump costs ~$0.01 at Haiku
prices, and the system prompt is marked for ephemeral cache so a batch
run pays for it once.

**Privacy.** Generating a spec requires sending Claude one real sample body
per template so it can construct the regex against ground truth. The
spec is then checked locally against up to 10 messages of the same
template; only if it misses one is that message shown to Claude on the
retry (at most two more, one per retry). After that the cached Spec
parses all future messages of that shape locally. If you don't want *any* raw body to
leave your machine, don't run `generate` — the `analyse` and `parse`
commands never touch the network.

## Exporting SMS

**Android (recommended)** — install
[SMS Backup & Restore](https://play.google.com/store/apps/details?id=com.riteshsahu.SMSBackupRestore).
Open it, Backup → include SMS only, choose "Backup to local device", copy
the resulting XML file off the phone (USB or cloud). Feed it to `ledger
analyse --input <file>`.

**iPhone + Mac** — turn on Settings → Messages → Text Message Forwarding
for your Mac. Every SMS then also lands in `~/Library/Messages/chat.db`,
which `ledger` reads directly (`--input ~/Library/Messages/chat.db`, or
`serve --messages` to keep up with new ones). Only received SMS from the
sender allowlist are selected, in SQL, so personal conversations are never
read. macOS protects that folder: give the app you run `ledger` from
(Terminal, Zed, …) Full Disk Access in System Settings → Privacy &
Security, then restart it.

**Plain-text exports** from other backup tools also work — the CLI
auto-detects them.

## Development

```sh
make test          # unit + fixture tests
make lint          # go vet + gofmt check
make build         # binary at bin/ledger
make analyse INPUT=/path/to/dump.xml
```

## Handling real data

- **Never commit real SMS.** `testdata/*.xml` and `*.dump` are gitignored.
  Real dumps stay outside the repo (or in `/tmp`).
- **Fixtures are synthetic.** `testdata/fixtures.json` contains obviously
  fake names (`JOHN DOE`), zeroed phones (`0244000000`), and dummy
  transaction IDs. The templates match real-world MoMo shapes.
- **Skeletons are PII-free by construction.** Every regex in
  `internal/fingerprint` is asserted against a leak check
  (`TestSkeletonPIIFree`). If you extend the masking rules, extend that
  test too.

## Design limitations (known)

The fingerprint rules trade absolute precision for simplicity. Known
over/under-masking:

- **Titlecase-pair words like `Transaction Id` get NAME-masked.** Doesn't
  hurt determinism (same template still collides) but makes skeletons
  chattier. Fixable with a template-word allowlist if it becomes
  annoying.
- **Free-text references are masked only up to 40 characters.**
  `Reference: Q.` and `Reference: rent.` share a fingerprint (`<TEXT>`),
  but a longer structured reference keeps its own shape, so it still gets
  its own template.
- **Business names in Titlecase (e.g. `Ecobank Ghana`) get masked as
  `<NAME>`.** Same reasoning as above; the rule spec asked for Title-case
  pair masking, and disambiguating merchant vs. human names is out of
  scope for milestone 1.

## Dashboard

`ledger serve` doubles as a dashboard: open its address (e.g.
`http://<hostname>.local:9090`) in Safari on your phone or Mac. The
BlackWater iOS app opens to the same dashboard, drawn natively.

It shows your balance (the latest balance each account's SMS stated,
summed across MTN MoMo, Ecobank, …) and a bar chart: each bar is the
balance at its end, with the money spent in it as the darker base. Pick
the range above the chart: **1M** (30 daily bars), **3M** and **1Y**
(weekly bars) or **All** (monthly bars back to your first transaction);
drag across it to see any bar's balance, spending and net change. Every group
opens as a full list — tap a bar for that day, week or month, an account
for its history, a pill for the transactions behind that total, or "See
all" — newest first under day headings, with chips for spent, received,
charges and transfers (`GET /api/transactions?from=&to=&account=&kind=`).
Tap a transaction to open it: what happened and to whom, then its details (date,
account, amount, fee, total, balance after, reference, transaction ID…)
and the original SMS. Over a
week or a month you usually spend more than you hold at its end, so on the
longer ranges the dark part fills most of each bar. The pills (spent,
received, charges) total the selected range. Then come your accounts and latest transactions; "Chart as a table"
lists every bar's numbers.

The page refreshes every 20 seconds, so a message shared from the phone
— or picked up from the Mac's Messages database with `serve --messages` —
shows up on its own. `serve` also reloads `templates.json` when it changes
and retries the pending queue, so a `ledger generate` run takes effect
without a restart. Use the **…** menu → **Show sample data** to see it
with made-up history. Numbers come from `GET /api/summary` (JSON; add
`?demo=1` for sample data). If the server runs with a token, the API
needs it too: choose **Set access token** in the menu, or open the page
once as `http://…:9090/#token=<token>`.

**Transfers between your own accounts** aren't spending or income: money
leaves one account and lands in another. They're left out of Spent and
Received and shown on their own ("Between your accounts"; ⇄ in the list).
Two rules find them: a payment whose counterparty is you — start `serve`
with `--owner "Your Full Name"` or set `LEDGER_OWNER` in `.env` — and the
same amount leaving one account and reaching another within 30 minutes.
Charges on a transfer still count as spending; they're real costs.

**Possible duplicates** — the same amount notified twice from one account
within 3 minutes — are flagged, not removed. Open one and choose "Don't
count it" or "It's separate"; the choice is saved in the ledger.

## Persistence

`ledger ingest` writes normalised transactions into a local SQLite file
(driver: `modernc.org/sqlite` — pure Go, no CGO). Idempotency is enforced
by hashing `(sender, body)` into `message_hash`; re-ingesting the same
dump is a no-op, not a source of duplicates.

Schema: one `transactions` table with `message_hash` UNIQUE, indexes on
`timestamp`, `direction`, `counterparty`, and `fingerprint`. Money is
stored as INTEGER pesewas for exact aggregation; timestamps are ISO-8601
UTC strings so ORDER BY works. When the message text has no date, the
timestamp comes from the source: the XML dump's `date`, the text export's
date line, or the moment you shared it from the phone.

A second table, `pending`, holds messages that couldn't become a
transaction yet — no cached spec, or the spec failed on that body —
including their raw text, so nothing shared from the phone is lost.
`ledger generate --db` writes specs for them and `ledger ingest --pending`
moves them into `transactions`.

Specs with direction `info` (promos, login codes, service notices) are
recognised but never stored: they are not transactions.

Each transaction also keeps its original SMS text (`body`), which the
dashboard's transaction view shows under **Message**. Rows stored before
that column existed get their text filled in the next time the same SMS is
ingested — `serve --messages` re-reads the history at startup, so a
restart is enough. `GET /api/transactions/{id}` returns one transaction
with its captured fields and text.

No app-level encryption in this milestone — rely on OS-level full-disk
encryption (Android, macOS FileVault, BitLocker) which is on by default
on modern devices. If you need at-rest encryption above that, wrap the DB
file with age or sops before syncing it anywhere.

## iOS client (POC)

The iOS side is a manual-share client: long-press an SMS in Messages →
Share → BlackWater → confirm sender → Send. The Share Extension POSTs
the message to your Mac's `ledger serve` endpoint over the LAN — the
Mac fingerprints, matches, normalises, and INSERTs it in real time.

Apple does not allow third-party apps to read SMS in the background at
all, on any framework. Share extensions are the ceiling on iOS. For a
personal-use POC this is fine — for a general-audience product, ship
Android instead.

Works on the free Apple Developer tier (no iCloud capability required).
Only prerequisite is that the phone and Mac share a Wi-Fi network while
you're saving messages.

See `ios/README.md` for the Xcode setup, sideload flow, and troubleshooting.

## Roadmap

- **Milestone 1 (done)** — fingerprinter, corpus reader, `analyse` + `parse` CLI.
- **Milestone 2 (done)** — LLM spec generator (`spec.Generate`) with
  validation loop, `ledger generate` CLI.
- **Milestone 3 (done)** — SQLite persistence, `ledger ingest`, `ledger sum`.
- **Milestone 4 (partial done)** — `internal/normalize` + `ledger export`;
  still pending: `internal/group` to dedupe paired debit/credit SMS.
- **iOS POC (done)** — Share Extension POSTs to `ledger serve` over the
  LAN; free-tier Apple Developer account works, no iCloud required.
- **Milestone 5** — Android client (native Kotlin + gomobile bind).
- **Ongoing** — community-contributed specs via PRs to
  `templates/templates.json` (diff-friendly, stable ordering, no PII).
