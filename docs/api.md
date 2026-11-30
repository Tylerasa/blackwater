# HTTP API

`ledger serve` answers on your network, by default at
`http://<your-mac>.local:9090`. The web dashboard and the iPhone app use
these endpoints, and so can your own scripts.

- **Money** is in pesewas, as integers: `4516` is GHS 45.16.
- **Times** are RFC 3339 in UTC (`2026-11-28T13:19:00Z`); **days** are
  `YYYY-MM-DD` in the Mac's time zone.
- **Access.** `/ingest` and every `/api/…` request need
  `Authorization: Bearer <token>`, or they get `401`. The token is the
  one the server printed at start: made on its first run and kept in the
  ledger, or yours from `--token` or `LEDGER_INGEST_TOKEN`. A server
  listening only on this Mac (`--addr 127.0.0.1:9090`) has none. `/` and
  `/health` are always open; neither shows transaction data.
- **Sample data.** Add `demo=1` to any `/api/…` GET to get the made-up
  data the dashboard's **Show sample data** uses.

| Method and path | Purpose |
|---|---|
| `GET /` | The web dashboard |
| `GET /health` | Is the server up, and how much does it know |
| `POST /ingest` | Store one SMS (the iPhone share sheet uses this) |
| `GET /api/summary` | Everything on the dashboard's first screen |
| `GET /api/transactions` | A list of transactions, filtered and paged |
| `GET /api/transactions/{id}` | One transaction, with its SMS |
| `POST /api/transactions/{id}` | Count or don't count a transaction |

## GET /health

```json
{"status": "ok", "specs": 350, "transactions": 6210, "authorized": true}
```

`specs` is the number of templates loaded; `transactions` the number
stored. `authorized` says whether the API would accept this request's
token (`true` when the server has none), so a client can check its token
here without reading any data. The iPhone app's **Save & Test** does
that.

## POST /ingest

Stores one message through the same pipeline as everything else.

```sh
curl -X POST http://localhost:9090/ingest \
  -H 'Content-Type: application/json' \
  -d '{"sender": "MobileMoney", "body": "Payment of GHS 5.00 to JOHN DOE.", "capturedAt": "2026-11-28T10:00:00Z"}'
```

| Field | Meaning |
|---|---|
| `sender` | The SMS sender ID, such as `MobileMoney` or `ECOBANK` (required) |
| `body` | The message text (required, up to 64 KB) |
| `capturedAt` | When it arrived; used when the message carries no date of its own |

```json
{"outcome": "unmatched", "fingerprint": "cd2797e8…", "skeleton": "MOBILEMONEY: payment of <amt> to <name>."}
```

`outcome` is one of `inserted`, `duplicate`, `ignored` (not a
transaction), `unmatched` (no template yet; queued), `execute_failed` or
`normalize_failed` (the template didn't fit; queued) and `store_failed`.
`inserted` also returns `rowId` and `direction`. A failure returns an
`error` string. The status is `200`, except `422` for the two queued
failures, `500` for `store_failed` and `400` for a missing field.

## GET /api/summary

Query: `range` is `1m` (default), `3m`, `1y` or `all`.

```json
{
  "generatedAt": "2026-11-28T16:48:47Z",
  "currency": "GHS",
  "sample": false,
  "balance": 1181386,
  "change": {"amount": -32065, "since": "2026-10-30"},
  "accounts": [
    {"id": "ECOBANK", "name": "Ecobank", "balance": 1103695, "asOf": "2026-11-26T10:22:00Z", "count": 63, "monthChange": -40001}
  ],
  "range": "1m",
  "bucket": "day",
  "days": [
    {"date": "2026-11-28", "to": "2026-11-28", "in": 0, "out": 4549, "fees": 33, "balance": 1181386}
  ],
  "period": {"from": "2026-10-30", "in": 707883, "out": 786640, "fees": 1945, "moved": 205055, "count": 63},
  "month": {"from": "2026-11-01", "in": 678681, "out": 721623, "fees": 1717, "moved": 205055, "count": 55},
  "recent": [
    {"id": 243, "time": "2026-11-28T13:19:00Z", "direction": "debit", "amount": 4516, "fee": 33, "tax": 0,
     "counterparty": "Pharmacy", "reference": "DEMO", "account": "MTN MoMo"}
  ],
  "count": 6210,
  "pending": 0,
  "dbPath": "/Users/you/ledger.db"
}
```

| Field | Meaning |
|---|---|
| `balance` | Sum of every account's latest stated balance; `null` before any message states one |
| `change` | `balance` now minus the balance at the end of the first bar that had one (`since`) |
| `accounts` | Per account: latest balance and when it was stated (`asOf`), messages seen, and money in minus out this month |
| `bucket` | What one bar covers: `day`, `week` or `month` |
| `days` | The chart's bars, oldest first, each from `date` to `to`. `out` includes fees; `balance` is the total at the end of the bar |
| `period` | Totals for the whole range. `in` and `out` leave out transfers between your own accounts, which are in `moved`; `fees` is included in `out` |
| `month` | The same totals for the current calendar month |
| `recent` | The latest 20 transactions, in the shape described under [the list](#get-apitransactions) |
| `pending` | Messages waiting for a template |
| `dbPath` | The ledger file, for the "waiting for a template" hint |

## GET /api/transactions

Lists transactions newest first. Every filter is optional.

| Query | Meaning |
|---|---|
| `from`, `to` | First and last day, inclusive, `YYYY-MM-DD` |
| `account` | An account ID: `MTNMOMO`, `TELECELCASH`, `ATMONEY`, `ECOBANK`, `FIDELITY`, `GTBANK`, `CALBANK`, `ABSA`, `GCB`, `STANBIC`; any other sender is its name in capitals without spaces |
| `kind` | `out` (spent), `in` (received), `fees` (anything with a charge), `moved` (transfers) |
| `offset`, `limit` | Paging; `limit` is 50 by default, 200 at most |

```json
{
  "items": [
    {"id": 243, "time": "2026-11-28T13:19:00Z", "direction": "debit", "amount": 4516, "fee": 33, "tax": 0,
     "counterparty": "Pharmacy", "reference": "DEMO", "account": "MTN MoMo"}
  ],
  "count": 217,
  "totals": {"from": "", "in": 0, "out": 2921714, "fees": 6613, "moved": 0, "count": 217},
  "next": 1
}
```

`count` and `totals` cover everything the filter matches, not just this
page. `next` is the `offset` of the next page and is left out on the last
one.

Each item has `id`, `time`, `direction` (`debit`, `credit`, `fee`,
`balance`), `amount`, `fee`, `tax`, `counterparty`, `reference` and
`account`, and when they apply:

| Field | Meaning |
|---|---|
| `transfer` | `true` for money moved between your own accounts |
| `transferWith` | The other account, when its side was found |
| `duplicateOf` | The ID of an earlier transaction this is probably a repeat of |
| `excluded` | `true` if you chose not to count it; it's listed but in no total |

## GET /api/transactions/{id}

```json
{
  "id": 3,
  "time": "2026-07-31T18:45:00Z",
  "direction": "debit",
  "amount": 6650,
  "fee": 49,
  "tax": 0,
  "total": 6699,
  "balance": 34287,
  "currency": "GHS",
  "counterparty": "Corner Shop",
  "reference": "DEMO",
  "account": "MTN MoMo",
  "accountId": "MTNMOMO",
  "sender": "MobileMoney",
  "fields": [{"label": "Transaction ID", "value": "5000000000"}],
  "body": "Payment made for GHS 66.50 to Corner Shop. Current Balance: GHS 342.87. Transaction ID: 5000000000. Fee charged: GHS 0.49.",
  "importedAt": "2026-11-26T12:00:00Z",
  "transfer": false,
  "excluded": false
}
```

| Field | Meaning |
|---|---|
| `total` | What left the account (amount, fee and tax); for money in, the amount |
| `balance` | The account's balance after it, or `null` if the message didn't say |
| `fields` | Everything else the template read, labelled, such as a transaction ID |
| `body` | The original SMS; empty if it isn't stored yet |
| `duplicateTime` | With `duplicateOf`: when that earlier transaction was notified |

Also `transfer`, `transferWith`, `duplicateOf` and `excluded`, as in the
list. An unknown ID returns `404`.

## POST /api/transactions/{id}

```sh
curl -X POST http://localhost:9090/api/transactions/3 \
  -H 'Content-Type: application/json' -d '{"excluded": true}'
```

`{"excluded": true}` leaves the transaction out of every total, for a
payment notified twice. `{"excluded": false}` counts it again and marks it
as confirmed, so it isn't flagged as a possible duplicate again. Returns
the transaction as above; `400` without `excluded`, `404` for an unknown
ID.
