# Command reference

Everything runs through one command, `ledger`. Build it with `make build`
(the binary is `bin/ledger`) and run it from the `blackwater` folder: the
template file defaults to `templates/templates.json` there, and settings
are read from `.env` in the current folder.

| Command | What it does |
|---|---|
| [`serve`](#serve) | Keeps the ledger up to date and serves the dashboard |
| [`ingest`](#ingest) | Stores the transactions in an SMS source |
| [`generate`](#generate) | Writes templates for new message formats, with Claude |
| [`sum`](#sum) | Prints the dashboard's totals |
| [`export`](#export) | Writes the transactions in an SMS source as CSV |
| [`analyse`](#analyse) | Lists the message formats in a source and which have templates |
| [`parse`](#parse) | Shows what the templates read from each message |
| [`rekey`](#rekey) | Re-files templates after the fingerprint rules change |

**Sources.** Every `--input` takes any of these; the format is detected.

- The Mac's Messages database, `~/Library/Messages/chat.db`
- An SMS Backup & Restore XML export
- A plain-text export: a date line, the sender and the message, with a
  blank line between messages
- A folder of JSON files, one message each:
  `{"sender": "...", "body": "...", "capturedAt": "..."}`

Only messages from money senders are read; `--allowlist` replaces that
list (comma-separated sender names).

## serve

```sh
./bin/ledger serve --db ~/ledger.db --messages ~/Library/Messages/chat.db
```

Runs the dashboard and its API on your network and keeps the ledger
current. With `--messages` it reads the SMS history at start and new SMS
every minute. It reloads `templates.json` when the file changes and
retries waiting messages against it. Stop it with Ctrl-C.

| Option | Default | Meaning |
|---|---|---|
| `--db` | required | The ledger file; created if missing |
| `--messages` | | The Messages database to read SMS from |
| `--addr` | `:9090` | Address to listen on |
| `--owner` | `LEDGER_OWNER` | Your full name, to recognise transfers between your own accounts |
| `--token` | `LEDGER_INGEST_TOKEN`, else one made on the first run and kept in the ledger | The access token the API and the share sheet require; none on a loopback `--addr` such as `127.0.0.1:9090` |
| `--templates` | `templates/templates.json` | Template file |

## ingest

```sh
./bin/ledger ingest --input ~/Downloads/sms-backup.xml --db ~/ledger.db
./bin/ledger ingest --pending --db ~/ledger.db
```

Stores every transaction in a source. Messages already in the ledger are
skipped, so it is safe to run again. Messages without a template wait in
the ledger's pending queue; `--pending` retries that queue instead of
reading a source.

| Option | Meaning |
|---|---|
| `--db` | The ledger file (required) |
| `--input` | The source to read |
| `--pending` | Retry the pending queue instead of `--input` |
| `--allowlist`, `--templates` | As above |

## generate

```sh
./bin/ledger generate --db ~/ledger.db
./bin/ledger generate --input ~/Library/Messages/chat.db --limit 20
```

Writes templates for message formats that don't have one, biggest first.
A format an existing template already fits reuses it; otherwise one sample
goes to Claude, and the result is checked against up to 10 messages of the
format before it is saved. See [Writing templates with
Claude](how-it-works.md#writing-templates-with-claude).

| Option | Default | Meaning |
|---|---|---|
| `--db` | | Work from the ledger's pending queue |
| `--input` | | Work from a source (use one of `--db` or `--input`) |
| `--limit` | `0` (no limit) | At most this many requests to Claude; reuses don't count |
| `--refit` | on | Also replace templates that fail on some messages of their own format: any message of a source, or a queued message with `--db` |
| `--refit-only` | off | Only replace such templates |
| `--fingerprint` | | Only this format (a fingerprint prefix) |
| `--llm` | `claude-code` | `claude-code` uses your Claude Code login; `api` uses `ANTHROPIC_API_KEY` |
| `--max-attempts` | `3` | Tries per format |
| `--dry-run` | off | Generate but don't save |
| `-y`, `--yes` | off | Skip the confirmation prompt |

The model is Haiku 4.5 unless `LEDGER_MODEL` names another, for example
`LEDGER_MODEL=claude-sonnet-5-5` for formats Haiku can't handle.

## sum

```sh
./bin/ledger sum --db ~/ledger.db --since 2026-01-01 --until 2026-01-31
```

Prints what the dashboard would show for the whole ledger or a date range:
spent, received, net, charges, and money moved between your own accounts.
Transactions you chose not to count are left out.

| Option | Meaning |
|---|---|
| `--db` | The ledger file (required) |
| `--since`, `--until` | First and last day, inclusive, as `2026-01-31` |
| `--owner` | Your name (or `LEDGER_OWNER`), for transfers |

## export

```sh
./bin/ledger export --input ~/Downloads/sms-backup.xml --output ledger.csv
```

Reads a source and writes one CSV row per transaction: time, direction,
amount, currency, counterparty, reference, balance, fee, tax, fingerprint
and sender. Amounts appear both in pesewas and in cedis. The summary goes
to the terminal, so `--output -` (the default) can be piped.

## analyse

```sh
./bin/ledger analyse --input ~/Library/Messages/chat.db --all
```

Groups a source's messages by format and lists them most common first,
with whether each has a template and the overall coverage. Use it to see
what `generate` would work on. It shows masked skeletons only, never
message text. `--all` includes formats seen once; `--min-samples` hides
rarer ones; `--skel-width` truncates skeletons (`0` for full).

## parse

```sh
./bin/ledger parse --input ~/Downloads/sms-backup.xml
```

Runs the templates over a source and prints what each read, followed by
the formats without a template. Mostly for checking a template.

## rekey

```sh
./bin/ledger rekey --input ~/Library/Messages/chat.db --dry-run
```

After a change to the fingerprint rules, moves each template to the new
fingerprints whose messages it still validates against, and drops keys no
message produces any more. Nothing leaves the Mac. `--dry-run` shows what
would change.

## Settings

Read from the environment or from `.env` in the current folder (see
`.env.example`).

| Variable | Used by | Meaning |
|---|---|---|
| `LEDGER_OWNER` | serve, sum | Your full name |
| `LEDGER_INGEST_TOKEN` | serve | Your own access token, instead of the one serve makes |
| `LEDGER_LLM` | generate | `claude-code` (default) or `api` |
| `LEDGER_MODEL` | generate | Model ID; Haiku 4.5 by default |
| `ANTHROPIC_API_KEY` | generate | Only with `LEDGER_LLM=api` |
