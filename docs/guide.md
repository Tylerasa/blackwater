# Using BlackWater

This guide covers getting your SMS into BlackWater, running it day to day,
reading the dashboard, and fixing the usual problems. For how it works
inside, see [How it works](how-it-works.md); for every command and option,
the [command reference](cli.md).

- [Getting your SMS in](#getting-your-sms-in)
- [Running the server](#running-the-server)
- [The dashboard](#the-dashboard)
- [When messages are waiting for a template](#when-messages-are-waiting-for-a-template)
- [Totals and exports from the command line](#totals-and-exports-from-the-command-line)
- [Troubleshooting](#troubleshooting)

## Getting your SMS in

BlackWater reads the SMS your bank and mobile-money provider send. It only
ever looks at messages from money senders: MTN MoMo, Telecel Cash
(including Vodafone Cash), AT Money (AirtelTigo), Ecobank, Fidelity,
GTBank, CalBank, Absa, GCB and Stanbic. Your personal conversations are
never read.

Templates for reading those messages are included for MTN MoMo, Ecobank,
Fidelity, CalBank, GTBank and Absa. Messages from Telecel Cash, AT Money,
GCB and Stanbic are recognised but wait until `ledger generate` learns
their formats; see [When messages are waiting for a
template](#when-messages-are-waiting-for-a-template).

There are three ways in.

### Mac with an iPhone (recommended)

With Text Message Forwarding, every SMS your iPhone receives also lands in
the Mac's Messages app, in `~/Library/Messages/chat.db`. BlackWater reads
that file directly: your whole history at once, then new messages as they
arrive, with nothing to do on the phone.

1. On the iPhone: **Settings → Messages → Text Message Forwarding**, and
   turn on your Mac.
2. On the Mac, macOS protects the Messages folder. Give the app you run
   BlackWater from (Terminal, Zed, iTerm…) access: **System Settings →
   Privacy & Security → Full Disk Access**, turn it on, then quit and
   reopen that app.
3. Start the server with `--messages` (see [Running the
   server](#running-the-server)).

### Android

Export your SMS with [SMS Backup & Restore](https://play.google.com/store/apps/details?id=com.riteshsahu.SMSBackupRestore)
(Backup → SMS only → Backup to local device), copy the XML file to the
Mac, and import it:

```sh
./bin/ledger ingest --input ~/Downloads/sms-backup.xml --db ~/ledger.db
```

Repeat with a newer export whenever you like: messages already in the
ledger are skipped. Plain-text exports from other backup tools work too;
the format is detected.

### iPhone share sheet, one message at a time

If the Mac doesn't get your SMS, the [BlackWater iPhone app](../ios/README.md)
adds a share option: in Messages, long-press an SMS, tap **Select**, then
**Share… → BlackWater**, pick the sender and tap **Send**. The Mac needs to
be running the server on the same Wi-Fi.

## Running the server

`ledger serve` keeps your ledger up to date and serves the dashboard. Run it
from the `blackwater` folder, so it finds `templates/templates.json` and
your `.env`:

```sh
./bin/ledger serve --db ~/ledger.db --messages ~/Library/Messages/chat.db
```

It prints the address to open and an access token:

```
reachable from iOS via http://your-mac.local:9090 (mDNS)
access token: CPJTCLTL6XSOC4L6PBHMXYRLWV (made now and kept in the ledger)
dashboard: open http://your-mac.local:9090/#token=CPJTCLTL6XSOC4L6PBHMXYRLWV once on each device;
```

The token keeps other people on your Wi-Fi out of your ledger. The server
makes it on the first run and keeps it in the ledger, so it stays the same
across restarts. Open the link with the token once on each device; the
browser remembers it. In the iPhone app, enter the address and the token
under **⋯ → Mac server…**. To choose your own token, set
`LEDGER_INGEST_TOKEN`. A server started with `--addr 127.0.0.1:9090`
only accepts this Mac and needs no token.

When it starts it reads your SMS
history (messages already stored are skipped, so restarts are cheap), then
checks for new SMS every minute. It also notices when `templates.json`
changes and retries waiting messages against it, so you never need to
restart it after `ledger generate`. Leave it running in a terminal tab;
stop it with Ctrl-C.

Settings go in `.env` (copy `.env.example`); the server reads it at start.

| Setting | What it does |
|---|---|
| `LEDGER_OWNER` | Your full name. Payments to and from you are recognised as transfers between your own accounts instead of spending and income. Strongly recommended. |
| `LEDGER_INGEST_TOKEN` | Your own access token, instead of the one the server makes and keeps in the ledger. |
| `LEDGER_LLM` | How `ledger generate` reaches Claude: `claude-code` (default, your Claude Code login) or `api`. |
| `LEDGER_MODEL` | The model for `ledger generate`; Haiku 4.5 by default. |
| `ANTHROPIC_API_KEY` | Only for `LEDGER_LLM=api`. |

## The dashboard

Open the server's address in Safari on your phone or Mac. On the iPhone,
**Share → Add to Home Screen** gives it an icon like an app. The BlackWater
iPhone app shows the same dashboard natively.

![The dashboard, a list of spending and one transaction](images/screens.png)

![The iPhone app with sample data: the dashboard, an account's transactions, a payment, and a transfer with its SMS](images/iphone.png)

**Your money** is the total of each account's latest balance, as the
bank's own SMS last stated it. The badge shows how much that changed over
the selected range.

**The chart** shows one bar per day, week or month. Pick the range above
it: **1M** (30 daily bars), **3M** and **1Y** (weekly bars) or **All**
(monthly bars back to your first transaction). Each bar is your balance at
the end of that day, week or month; its darker base is what you spent in
it. When spending is larger than the balance, which is common over a week
or a month, the bar is all dark and its height is the spending. Drag
across the chart to read any bar: the big number, the legend and the label
follow your finger. **Tap** a bar to list its transactions.

**The pills** under the chart total the selected range: **Spent**,
**Received**, **Charges** (fees and taxes, already included in Spent) and
**Between your accounts**. Tap one to list the transactions behind it.

**Accounts** lists each account with its last stated balance. Tap one for
its whole history.

**Recent** shows the latest 20 transactions; **See all** lists everything.
**Chart as a table**, at the bottom, lists every bar's numbers.

The page refreshes every 20 seconds, so new SMS appear on their own.

### Lists

Every list runs newest first under day headings, with the count and total
at the top. The chips narrow it to **Spent**, **Received**, **Charges** or
**Transfers**. Scroll to load more; tap a transaction to open it.

### A transaction

The top shows what happened (Sent, Received, Charge or Moved between your
accounts), the amount, who it was to or from, and the account. **Details**
lists the date, amount, fee, tax, total, balance after, reference and
anything else the message stated, such as a transaction ID. **Message**
shows the original SMS.

### Transfers between your own accounts

Moving money from Fidelity to your MoMo wallet isn't spending, and it
isn't income when it lands. BlackWater counts these transfers separately,
under **Between your accounts**, and shows them with ⇄. A transaction is a
transfer when:

- the person it went to, or came from, is you (set `LEDGER_OWNER`), or
- the same amount leaves one of your accounts and reaches another within
  30 minutes.

Charges on a transfer are still counted as spending; they're real costs.
A transfer to an account BlackWater doesn't see (a Telecel Cash wallet,
say) is still recognised by your name.

### Possible duplicates

Some payments are notified twice. When the same amount leaves the same
account twice within 3 minutes, the second one is marked **Possible
duplicate**. Open it and choose **Don't count it** or **It's separate**.
Your choice is saved; a transaction you don't count stays in the lists,
struck through, but is left out of every total.

### The menu

The **⋯** menu has **Show sample data** (made-up months of history, to see
the dashboard working before you have your own), **Refresh** and **Set
access token** (the token the server printed; opening the link with
`#token=` sets it for you).

## When messages are waiting for a template

BlackWater reads each message format with a template, a pattern that
picks out the amount, the balance, who it was to and so on. When a
message arrives in a format it hasn't seen, it waits in a queue and the
dashboard says so:

> 3 messages are waiting for a template. On your Mac, from the blackwater
> folder, run `./bin/ledger generate --db ~/ledger.db`.

Run that command. For each new format it first tries the templates you
already have (a cousin of a known format often fits), and only then asks
Claude to write one. Each new template is checked against up to 10
messages of that format before it's saved. The running server picks the
new templates up within a minute and stores the waiting messages.

The same command handles a message whose format has a template that
doesn't read it, say because the bank changed its wording slightly. It
rewrites that template, and checks the new one against messages of the
format already in your ledger, so they keep working.

What leaves your Mac: one real sample message per new format, plus at
most one more per retry when a template misses a message. Nothing else.

Messages with no amount at all, such as login codes, promotions and
service notices, are never queued: they can't be transactions.

If a template keeps failing, try a stronger model:

```sh
LEDGER_MODEL=claude-sonnet-5-5 ./bin/ledger generate --db ~/ledger.db
```

To recheck every template against your whole history, not only the
queue, and rewrite any that miss some messages:

```sh
./bin/ledger generate --input ~/Library/Messages/chat.db --refit-only
```

## Totals and exports from the command line

```sh
# the dashboard's totals for all time, or a date range
./bin/ledger sum --db ~/ledger.db
./bin/ledger sum --db ~/ledger.db --since 2026-01-01 --until 2026-01-31

# a CSV of an SMS export, for a spreadsheet
./bin/ledger export --input ~/Downloads/sms-backup.xml --output ledger.csv
```

## Troubleshooting

**"authorization denied" or "unable to open" when reading Messages.** The
app you run BlackWater from needs Full Disk Access (see [Mac with an
iPhone](#mac-with-an-iphone-recommended)), and has to be reopened after
you grant it.

**The phone can't reach the dashboard.** The phone and the Mac must be on
the same Wi-Fi and the server must be running. Use exactly the address the
server printed; run `hostname` on the Mac if you're unsure of the name. If
the iPhone asked about **Local Network** access and you declined, turn it
on in Settings → Privacy & Security → Local Network.

**Spending looks far too high.** Check that `LEDGER_OWNER` is set to your
name as your bank writes it (two of its words are enough). Without it,
money moved between your own accounts counts as spending. Also look for
**Possible duplicate** marks.

**An account's balance looks out of date.** Balances come from the
messages that state one. Notices and promotions don't, and a message
still waiting for a template isn't read yet.

**"This server needs an access token" or a 401 error.** The device
doesn't have the token yet, or has an old one. Open the link the server
printed (`…/#token=…`), or enter the token under **⋯ → Set access token**
on the web, or **⋯ → Mac server…** in the iPhone app.

**The share sheet says "Queued on your Mac".** That message's format has
no template yet. Run `ledger generate` as above.

**The iPhone app says "BlackWater is no longer available".** Apps
installed from Xcode with a free Apple ID stop opening after 7 days.
Connect the phone and press Run in Xcode again.

**A new dashboard feature doesn't show up.** The server you're running
was built before it. Run `make build`, stop the server with Ctrl-C, start
it again and refresh the page.
