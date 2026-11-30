# How it works

BlackWater turns bank and mobile-money SMS into a ledger without asking a
language model about every message. Each message format is parsed by a
template, a regular expression written once (by Claude) and then applied
locally to every message of that format. This document follows a message
from the SMS to the dashboard and explains the decisions along the way.

- [The pipeline](#the-pipeline)
- [Fingerprints](#fingerprints)
- [Templates](#templates)
- [Writing templates with Claude](#writing-templates-with-claude)
- [Storing a message](#storing-a-message)
- [From transactions to the dashboard](#from-transactions-to-the-dashboard)
- [Privacy](#privacy)
- [Known limitations](#known-limitations)
- [Code map](#code-map)

## The pipeline

```mermaid
flowchart TD
    subgraph sources[Where SMS come from]
        direction LR
        chat[Mac Messages database<br/>chat.db]
        xml[SMS export<br/>XML or text]
        share[iPhone share sheet<br/>POST /ingest]
    end

    sources --> fp[Fingerprint<br/>mask the variable parts, hash the rest]
    fp --> lookup{Template<br/>for this fingerprint?}
    lookup -- no amount at all --> skip[Not a transaction]
    lookup -- none yet --> queue[(Pending queue)]
    queue -. ledger generate .-> claude[Claude writes a template,<br/>checked on up to 10 messages]
    claude --> templates[(templates.json)]
    templates --> lookup
    lookup -- found --> run[Run the template<br/>amount, balance, who, fees…]
    run --> norm[Normalise<br/>pesewas, timestamps]
    norm --> db[(Ledger<br/>SQLite)]
    db --> report[Report<br/>transfers, duplicates,<br/>totals, bars]
    report --> web[Web dashboard]
    report --> app[iPhone app]
```

Every source feeds the same function (`pipeline.IngestOne`), so a message
is treated the same whether it came from the Messages database, an
export or the share sheet.

## Fingerprints

Two messages of the same format differ only in their variable parts: the
amount, the names, the reference, the date. `internal/fingerprint` masks
those parts with tokens and hashes what's left, so every message of one
format gets the same fingerprint, and that fingerprint is the key to its
template.

```
Payment made for GHS 45.16 to JOHN DOE. Current Balance: GHS 776.91. Reference: Q. Transaction ID: 50000000001.
MOBILEMONEY: payment made for <amt> to <name>. <name>: <amt>. reference: <text>. <name>: <ref>.
```

("Current Balance" and "Transaction ID" become `<name>` too: any two
capitalised words do. A one-word payee such as `PHARMACY` isn't masked,
so the same template splits into a fingerprint per one-word payee.)

The masks run in a fixed order, because each one would otherwise eat
parts of the next:

| Order | Token | Masks |
|---|---|---|
| 1 | `<TEXT>` | the free text after `Reference:`, up to the full stop (40 characters at most) |
| 2 | `<AMT>` | amounts with a currency: `GHS 5.00`, `GH¢50`, `GHS .50`, `GHS-5.00`, `5.00 GHS` |
| 3 | `<MSISDN>` | Ghanaian phone numbers: `0244…`, `+233…`, `233…` |
| 4 | `<DATE>` | dates in numeric or month-name forms |
| 5 | `<TIME>` | times, with or without seconds and AM/PM |
| 6 | `<REF>` | runs of 8 or more letters and digits that contain a digit |
| 7 | `<NUM>` | any other number |
| 8 | `<NAME>` | two or more capitalised words in a row |

The result is lowercased, spacing around commas and full stops is
normalised, and the sender is prefixed (`MOBILEMONEY: …`) before hashing.
The masked text, the skeleton, contains no personal data by construction,
so it is safe to print and log; `TestSkeletonPIIFree` guards that. Note
that writing a template needs more than the skeleton: Claude also gets one
real, unmasked message of the format (see below).

A message whose skeleton has no amount (neither `<AMT>` nor a bare
decimal) cannot be a transaction and is set aside without a template.

## Templates

A template (a "spec" in the code) is a regular expression with named
groups, plus what each group means and what the message does:

```json
{
  "fingerprint": "765b2e11b1…",
  "sender": "MobileMoney",
  "pattern": "^Payment made for GHS\\s*(?P<amount>[0-9.,]+) to (?P<counterparty>.+?)\\. Current Balance: GHS\\s*(?P<balance>[0-9.,]+)…",
  "fields": {
    "amount": {"kind": "amount"},
    "counterparty": {"kind": "counterparty"},
    "balance": {"kind": "balance"},
    "fee": {"kind": "fee", "optional": true}
  },
  "direction": "debit",
  "version": 1
}
```

Field kinds are `amount`, `balance`, `fee`, `counterparty`, `reference`,
`date`, `time`, `currency`, `msisdn` and `other`. The direction is
`debit`, `credit`, `fee`, `balance`, or `info` for a format that never
moves money (a promotion or a login code), which is recognised and then
ignored.

All templates live in `templates/templates.json`, sorted so changes diff
cleanly. They contain no personal data and are committed, so a format
learned once works for everyone.

## Writing templates with Claude

`ledger generate` finds the formats that need a template: fingerprints
with no template (skipping those with no amount), and templates that fail
on some messages of their own fingerprint ("refits"). With `--input` it
looks at a whole source; with `--db`, at the pending queue, taking the
messages a refit must still read from the transactions stored under that
fingerprint. Then, biggest first:

1. **Reuse.** If a template you already have from the same sender fits
   every message checked for this format, it's reused without a request.
   Big formats go first, so smaller cousins can borrow what was just
   written. Templates for `info` formats are never reused.
2. **Ask Claude.** One sample message and its skeleton go to Claude with
   a fixed prompt (`internal/spec/prompt.go`) asking for the JSON above.
3. **Check.** The template must compile, match the sample, fill every
   required field, and give values that normalise (an amount that reads
   as money, say): the same steps ingest takes, so a template that passes
   never leaves a message stuck in the queue. It must do the same for up
   to 9 more messages of the format. Those extra messages are checked locally; if one fails, it is
   shown to Claude on the retry so it can generalise. Three attempts.
4. **Save.** Only templates that pass are written, one at a time, so an
   interrupted run keeps what it finished.

Claude is reached through the Claude Code CLI by default (`claude -p` on
your logged-in plan, with no tools, no MCP servers and no settings or
hooks, run outside the repo, with thinking off for speed), or through the
API with `--llm api`. The model is Haiku 4.5 unless `LEDGER_MODEL` says
otherwise; Sonnet handles the formats Haiku can't. A request is small:
through the API, a run of 25 new formats costs about a cent at Haiku
prices, and the fixed prompt is cached so a run pays for it once.

When the fingerprint rules change, every template's key moves.
`ledger rekey` re-files each template under the new fingerprints whose
messages it still validates against.

## Storing a message

`pipeline.IngestOne` takes a sender, a body and the time it arrived:

| Outcome | What happened |
|---|---|
| `inserted` | Parsed and stored as a new transaction. |
| `duplicate` | The same message (same sender and text) is already stored. |
| `ignored` | Not a transaction: an `info` template, or no amount at all. |
| `unmatched` | No template yet; kept in the pending queue. |
| `execute_failed` | The template didn't fit this message; queued. |
| `normalize_failed` | Fields were read but an amount couldn't be parsed; queued. |
| `store_failed` | The database failed; nothing changed. |

The ledger is one SQLite file (pure-Go `modernc.org/sqlite`, no C
compiler needed) with three tables: `transactions`, `pending` and
`settings`. The
schema upgrades itself when the program adds a column.

- **Money** is stored in pesewas (integers), so totals are exact.
- **Timestamps** are UTC strings, so sorting by them works. They come
  from the message's own date when the template reads
  one, otherwise from the source: the Messages database's time, the
  export's date, or the moment you shared it from the phone.
- **Duplicates** are recognised by a hash of the sender (in any case) and
  the text, so re-reading your whole history is harmless.
- **The SMS text** is stored with each transaction for the transaction
  view. Rows stored before that existed get their text when the same SMS
  is read again.
- **The pending queue** holds messages that couldn't be stored yet, with
  their text. It is retried after `ledger generate`, and the running
  server retries it whenever `templates.json` changes.
- **Your choices** on possible duplicates are the `excluded` and
  `confirmed` columns.
- **The `settings` table** holds the access token `ledger serve` made.

## From transactions to the dashboard

`internal/report` turns the stored transactions into what the dashboard
shows. It is a set of pure functions of the transactions and the current
time, so the web page, the iPhone app, `ledger sum` and the tests all get
the same numbers.

**Balances.** Each account's balance is the last balance its SMS stated
("Current Balance: GHS …"). A message that states none doesn't change it.
"Your money" is the sum over accounts. Senders are grouped into accounts,
so `MobileMoney` and `MTN MoMo` are one account.

**Transfers.** Money moved between your own accounts is neither spent nor
received. Two rules find it:

- *By name.* A debit whose recipient is you, or a credit whose sender is
  you (at least two words of `LEDGER_OWNER`). The template's
  counterparty is used rather than the whole SMS, because banks also name
  you as the beneficiary of every credit, salary included.
- *By pairing.* A debit from one account and a credit of exactly the same
  amount to another within 30 minutes. Both sides are marked.

A transfer's amount goes into "moved" instead of in or out. Its charges
still count as spending.

**Possible duplicates.** The same amount, account and direction within 3
minutes, from a different format or to the same party, is flagged and
never removed automatically. "Don't count it" sets `excluded` on the row;
any "count it" choice sets `confirmed`, so it isn't flagged again.
Excluded rows stay listed but are left out of every total.

**Bars.** 1M is 30 daily bars, 3M and 1Y are 13 and 52 weekly bars ending
today, All is monthly back to the first transaction. Each bar carries
money in, money out, charges and the balance at its end.

## Privacy

- The ledger (`~/ledger.db`) holds your transactions and their SMS text.
  It stays on your Mac, is gitignored, and is never uploaded.
- Only SMS from the money senders in `corpus.DefaultAllowlist` are read,
  selected in SQL when reading the Messages database, so personal
  conversations are never loaded.
- Skeletons and templates contain no personal data; templates are
  committed and shared.
- Writing a template sends Claude one real sample message of that format,
  plus at most one more per retry. Nothing else leaves the Mac, and only
  `ledger generate` uses the network: `analyse`, `parse`, `ingest`,
  `sum`, `export` and `rekey` work offline. Through the API, requests
  aren't used for training by default; on a Claude plan, that follows the
  training setting in your claude.ai privacy settings.
- There's no encryption inside the app; the ledger relies on FileVault,
  which is on by default. Encrypt the file yourself (with `age`, say)
  before copying it anywhere.
- The server listens on your local network, so the API and `/ingest`
  require an access token: made on the first run and kept in the ledger's
  `settings` table, or your own from `LEDGER_INGEST_TOKEN`. Tokens are
  compared in constant time. Only a server bound to this Mac
  (`--addr 127.0.0.1:9090`) runs without one.
- Real SMS never go into the repo: `testdata/fixtures.json` is synthetic
  (`JOHN DOE`, `0244000000`), and `*.dump` and `testdata/*.xml` are
  gitignored. Keep real exports outside the repo.
- If you change the masking rules, extend `TestSkeletonPIIFree` with
  them.

## Known limitations

- **Free text longer than 40 characters** after `Reference:` keeps its
  own shape, so long structured references get their own templates.
- **One-word names aren't masked** (`PHARMACY`, `MELCOM`), so a format
  gets one fingerprint per one-word payee. Reusing templates covers most
  of these without new requests to Claude.
- **Capitalised words are masked as names**, merchants included
  (`City Supermarket` → `<NAME>`). It costs nothing in correctness but
  makes skeletons less readable.
- **Balances only change when a message states one.**
- **Transfers by pairing need exact amounts** within 30 minutes. A
  transfer whose two sides differ (a fee taken from the amount) is only
  found by your name.
- **Phone-shared messages** are dated when you shared them unless the
  text carries its own date.
- **`ledger export` reads SMS exports**, not the ledger.
- **iOS cannot read SMS in the background.** The Mac's Messages database
  is the automatic route; the share sheet is manual.

## Code map

```
cmd/ledger/            the ledger command: analyse, parse, generate, rekey, ingest, sum, export, serve
cmd/ledger/web/        the web dashboard (one HTML file, built into the binary)
internal/fingerprint/  masking and hashing
internal/corpus/       readers: Messages database, XML, text, JSON folder; the sender allowlist
internal/spec/         templates: type, validation, matcher, store, Claude clients, generation
internal/normalize/    template captures → a transaction (pesewas, timestamps)
internal/store/        the SQLite ledger and pending queue
internal/pipeline/     IngestOne, shared by ingest, serve and the share sheet
internal/report/       balances, bars, totals, transfers, duplicates, lists, sample data
ios/                   the iPhone app and share extension (see ios/README.md)
templates/             templates.json
testdata/              synthetic fixtures
docs/                  this documentation
```

Run `make test` for the tests and `make lint` for `go vet` and formatting.
