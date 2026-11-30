# BlackWater

BlackWater turns the SMS your bank and mobile-money wallet send you into a
ledger and a dashboard: what you have, what you spent, what came in, and
where it went. It runs on your Mac and works offline except when it
learns a new message format.

Templates are included for MTN MoMo, Ecobank, Fidelity, CalBank, GTBank
and Absa. Telecel Cash, AT Money, GCB and Stanbic messages are recognised,
but have no templates yet: they wait until you run `ledger generate`,
which learns their formats. The included templates come from one
person's messages, so a format they never received is learned the same
way.

![The dashboard, a list of spending and one transaction, with sample data](docs/images/screens.png)

The [iPhone app](ios/README.md) shows the same dashboard natively:

![The iPhone app with sample data: the dashboard, an account's transactions, a payment, and a transfer with its SMS](docs/images/iphone.png)

- **No bank logins or APIs.** Your SMS already state every payment and
  balance; BlackWater reads them.
- **Your whole history at once.** With an iPhone, it reads the Mac's
  Messages, back to your first SMS, then new ones as they arrive.
- **Spending you can trust.** Money moved between your own accounts isn't
  counted as spending, and payments notified twice are flagged.
- **Private.** The ledger stays on your Mac, and messages are read by
  templates on your Mac. Only teaching it a new format sends anything
  out: one real sample message of that format, to Claude.

## Quick start

You need a Mac with [Go](https://go.dev/dl/) 1.26 or later, and an iPhone
with Text Message Forwarding (Android works too: see the
[guide](docs/guide.md#android)).

1. **Build it.**

   ```sh
   git clone https://github.com/Tylerasa/blackwater.git
   cd blackwater
   make build
   ```

2. **Forward your SMS to the Mac.** On the iPhone, **Settings → Messages
   → Text Message Forwarding**, turn on your Mac. On the Mac, **System
   Settings → Privacy & Security → Full Disk Access**: turn on the app
   you'll run BlackWater from (Terminal, say), then quit and reopen it.

3. **Tell it your name**, so transfers between your own accounts aren't
   counted as spending:

   ```sh
   cp .env.example .env
   # then set LEDGER_OWNER=Your Full Name in .env
   ```

4. **Start it.**

   ```sh
   ./bin/ledger serve --db ~/ledger.db --messages ~/Library/Messages/chat.db
   ```

   It reads your SMS history, then checks for new SMS every minute. It
   also prints an access token, made on the first run and kept in the
   ledger, and a link that includes it, such as
   `http://your-mac.local:9090/#token=…`. Open that link once in Safari on
   the Mac and on the phone (same Wi-Fi); after that the plain address
   works.

5. **Teach it new formats.** Messages in a format with no template yet
   wait in a queue, and the dashboard tells you how many. With
   [Claude Code](https://claude.com/claude-code) installed and logged in,
   run:

   ```sh
   ./bin/ledger generate --db ~/ledger.db
   ```

   The running server picks the new templates up within a minute. MTN
   MoMo, Ecobank and Fidelity have many templates already, so most of
   their messages are read without this step. CalBank, GTBank and Absa
   have only a few, and Telecel Cash, AT Money, GCB and Stanbic none, so
   theirs mostly need it.

## Documentation

| | |
|---|---|
| [Guide](docs/guide.md) | Getting your SMS in, the dashboard, transfers and duplicates, troubleshooting |
| [How it works](docs/how-it-works.md) | Fingerprints, templates, how Claude writes them, storage, privacy, limitations |
| [Command reference](docs/cli.md) | Every `ledger` command and option, and the settings |
| [HTTP API](docs/api.md) | The endpoints behind the dashboard and the iPhone app |
| [iPhone app](ios/README.md) | Building the app and share extension in Xcode |

## How it works, briefly

Every SMS is reduced to a fingerprint: the amounts, names, numbers and
dates are masked and what's left is hashed, so all messages of one format
share a fingerprint. Each fingerprint has a template, a regular expression
that reads the amount, balance, fee and the other party. The first time a
format is seen, Claude writes its template from one sample, and it is
checked against up to ten real messages before it's kept. From then on,
every message of that format is read on your Mac, instantly. The
templates contain no personal data and live in
[`templates/templates.json`](templates/templates.json), so a format
learned once works for everyone. More in [How it works](docs/how-it-works.md).

### How a new template is checked

`ledger generate` keeps a template only once it has read your own
messages correctly:

1. **Reuse first.** If a template you already have from the same sender
   reads this format's messages, it is reused and Claude isn't asked.
2. **One sample to Claude.** Otherwise Claude gets the format's masked
   skeleton and one real message of it, unmasked: a regular expression
   has to be written against real text. It answers with a template.
3. **Checked against your messages.** On your Mac, the template must
   compile, have a known direction, match the sample, read a value for
   every required field (the amount, the balance, the other party…), and
   give values that can be stored (an amount BlackWater can read as
   money). Then it must do the same for up to 9 more messages of the same
   fingerprint, taken from your export, the Messages database or the
   pending queue.
4. **Retried with what it missed.** If a message doesn't fit, the next
   attempt shows Claude the error and the first message that failed. After
   three attempts the format is skipped for this run and its messages
   keep waiting.
5. **Refit when the wording drifts.** A template already in
   `templates.json` that fails on some messages of its fingerprint is
   rewritten the same way, and the replacement must still read the
   messages the old one did. With `--input`, every template is rechecked
   against your whole history; with `--db`, the ones that failed on a
   queued message are, and the messages they must still read come from
   your ledger.

Only templates that pass are saved, one at a time, so an interrupted run
keeps its work.

## Privacy

Your ledger is a file on your Mac (`~/ledger.db`) and never leaves it.
Only SMS from money senders are read; your conversations aren't. The one
thing that sends anything off your network is `ledger generate`: one real
sample message per new format to Claude (and at most two more if its
first tries miss). The dashboard is served on your Wi-Fi behind an access
token. Details in [How it works](docs/how-it-works.md#privacy).

## Development

```sh
make test     # all tests
make lint     # go vet and gofmt
make build    # bin/ledger
```

Never commit real SMS. Fixtures in `testdata/` are synthetic, real
exports stay outside the repo, and new templates are checked for names,
phone numbers and account numbers before they're committed. New
templates for formats you've seen are welcome as pull requests to
`templates/templates.json`.

## Roadmap

Done:

- Fingerprinting, templates written by Claude and checked on real
  messages, reuse and refitting of templates
- The SQLite ledger with a pending queue
- Reading the Mac's Messages database, history and new SMS
- The web dashboard and the iPhone app: ranges, lists, transaction
  details, transfers between your accounts, possible duplicates
- The iPhone share extension

Next:

- An app icon
- An Android app that reads SMS on the phone
