# BlackWater

BlackWater turns the SMS your bank and mobile-money wallet send you into a
ledger and a dashboard: what you have, what you spent, what came in, and
where it went. It runs on your Mac, works offline, and is built for
Ghana's MTN MoMo, Telecel Cash, AT Money, Ecobank, Fidelity, GTBank,
CalBank, Absa, GCB and Stanbic messages.

![The dashboard, a list of spending and one transaction, with sample data](docs/images/screens.png)

- **No bank logins or APIs.** Your SMS already state every payment and
  balance; BlackWater reads them.
- **Your whole history at once.** With an iPhone, it reads the Mac's
  Messages, back to your first SMS, then new ones as they arrive.
- **Spending you can trust.** Money moved between your own accounts isn't
  counted as spending, and payments notified twice are flagged.
- **Private.** The ledger stays on your Mac. Messages are read by
  templates on your Mac, not sent to a model one by one.

## Quick start

You need a Mac with [Go](https://go.dev/dl/) 1.25 or later, and an iPhone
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

   It reads your SMS history, then checks for new SMS every minute, and
   prints the dashboard's address, such as
   `http://your-mac.local:9090`. Open it in Safari on the Mac or the
   phone (same Wi-Fi).

5. **Teach it new formats.** Messages in a format with no template yet
   wait in a queue, and the dashboard tells you how many. With
   [Claude Code](https://claude.com/claude-code) installed and logged in,
   run:

   ```sh
   ./bin/ledger generate --db ~/ledger.db
   ```

   The running server picks the new templates up within a minute. The
   templates in this repo already cover the common formats.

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

## Privacy

Your ledger is a file on your Mac (`~/ledger.db`) and never leaves it.
Only SMS from money senders are read; your conversations aren't. The one
thing that uses the network is `ledger generate`, which sends Claude one
sample message per new format (and at most two more if its first tries
miss). Details in [How it works](docs/how-it-works.md#privacy).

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
