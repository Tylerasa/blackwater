# BlackWater for iPhone

The iPhone app has two parts:

- **The app** shows your dashboard, drawn natively: balance, chart and
  ranges, accounts, lists and transaction details, the same as the web
  dashboard. It reads them from `ledger serve` on your Mac.
- **The share extension** sends one SMS to the Mac from the Messages
  share sheet. You only need it if your Mac doesn't receive your SMS
  through Text Message Forwarding; if it does, `serve --messages` picks
  them all up on its own (see the [guide](../docs/guide.md#getting-your-sms-in)).

Both talk to the Mac over your Wi-Fi. There's no cloud, and a free Apple
ID is enough to install it.

![The iPhone app with sample data: the dashboard, an account's transactions, a payment, and a transfer with its SMS](../docs/images/iphone.png)

```
iPhone                                   Mac
  BlackWater app ──── GET /api/… ────▶  ledger serve ──▶ ~/ledger.db
  Share extension ─── POST /ingest ──▶       ▲
                                             │ every minute
                         Messages database (Text Message Forwarding)
```

## What's here

```
BlackWater/                      the app
  BlackWaterApp.swift              opens the dashboard
  DashboardView.swift              balance, chart, ranges, accounts, recent
  TransactionsListView.swift       a full list: a bar, an account, a total
  TransactionView.swift            one transaction: details and the SMS
  Summary.swift                    the API's data types and requests
  ContentView.swift                Mac server settings
  InboxStore.swift                 settings shared with the extension
  BlackWater.entitlements          the App Group
BlackWaterShareExtension/        the share extension
  ShareViewController.swift        pick the sender, send, show the result
  Info.plist                       share-sheet and local-network settings
  BlackWaterShareExtension.entitlements
```

No Xcode project is committed; you create one once, as below.

## Setting up the Xcode project

You need a Mac with Xcode 16 or later, an iPhone on iOS 16 or later, and
an Apple ID (free is fine).

### 1. Create the project

In Xcode, **File → New → Project… → iOS → App**:

- **Product Name:** `BlackWater`
- **Team:** your Apple ID (add it under Xcode → Settings → Accounts)
- **Organization Identifier:** your own reverse domain, such as
  `com.yourname`
- **Interface:** SwiftUI, **Language:** Swift, **Storage:** None

Save it anywhere, for example in this `ios/` folder. Then delete the
`BlackWaterApp.swift` and `ContentView.swift` Xcode created.

### 2. Add the app's files

Right-click the **BlackWater** group → **Add Files to "BlackWater"…** and
select the seven `.swift` files in `ios/BlackWater/`. Leave **Copy items
if needed** off, so Xcode uses the repo's files and picks up changes when
you pull; tick only the **BlackWater** target.

If your project copies the files instead (Xcode's folder groups do),
copy the changed files over after each pull, or the app won't change.

### 3. Add the share extension

**File → New → Target… → iOS → Share Extension**, named
`BlackWaterShareExtension`, same team; activate the scheme if asked.

Delete the `ShareViewController.swift` and `Info.plist` Xcode created in
it, then **Add Files…** `ShareViewController.swift` and `Info.plist` from
`ios/BlackWaterShareExtension/`, ticking only the
**BlackWaterShareExtension** target.

### 4. Share `InboxStore.swift` with the extension

Select `InboxStore.swift` → **File Inspector** → **Target Membership** →
tick **BlackWaterShareExtension** as well. The app and the extension both
need it: it's where the Mac's address and the token are kept.

### 5. Add an App Group to both targets

For the **BlackWater** target, then again for
**BlackWaterShareExtension**: **Signing & Capabilities → + Capability →
App Groups**, and add `group.com.tylerasa.blackwater`.

The group must be the same on both targets and match
`InboxStore.appGroupID` in `InboxStore.swift`. To use your own, change
all three.

### 6. Allow the local network

The app's target → **Info** tab, add:

- `NSAppTransportSecurity` (Dictionary) with `NSAllowsLocalNetworking` =
  `YES`
- `NSLocalNetworkUsageDescription` (String): "BlackWater talks to your
  Mac's ledger server on the local network."

Without these, iOS blocks connections to `.local` addresses. The
extension's `Info.plist` already has them.

### 7. Set the minimum iOS version

Both targets → **General → Minimum Deployments → iOS 16.0**.

### 8. Install it on your phone

Connect and unlock the iPhone, choose it as the run destination (the
simulator's Messages can't share), select the **BlackWater** scheme and
press **Run**.

The first time, the phone refuses an untrusted developer: on the iPhone,
**Settings → General → VPN & Device Management → your Apple ID → Trust**,
then run again. iOS 16 and later also ask you to turn on **Developer
Mode** in **Settings → Privacy & Security**.

With a free Apple ID the app stops opening after 7 days ("BlackWater is
no longer available"). Run it from Xcode again to renew it.

## Connecting to your Mac

1. Start the server on the Mac, from the `blackwater` folder:

   ```sh
   ./bin/ledger serve --db ~/ledger.db --messages ~/Library/Messages/chat.db
   ```

   Leave out `--messages` if you'll only use the share sheet. It prints
   the address and the access token to use:

   ```
   reachable from iOS via http://your-mac.local:9090 (mDNS)
   access token: CPJTCLTL6XSOC4L6PBHMXYRLWV (made now and kept in the ledger)
   ```

2. Open BlackWater on the phone. Tap **Set Mac address** (later: **⋯ →
   Mac server…**) and enter that address exactly and the token. The
   token stays the same across restarts.

3. Tap **Save & Test**. It checks the address and the token:

   | Status | Meaning |
   |---|---|
   | 🟢 **Connected** | Both work. Tap **Done** to see your dashboard |
   | 🟠 **Reachable, but it needs the access token** | Enter the token the server printed |
   | 🟠 **Reachable, but the token is wrong** | Check it against the server's output |
   | 🔴 **Unreachable** | See [Troubleshooting](#troubleshooting) |

   It also shows the numbers of cached specs (templates) and stored
   transactions.

Allow **Local Network** access when iOS asks.

## Sending an SMS from the share sheet

1. In Messages, long-press a MoMo or bank SMS and tap **Select**.
2. Tap **Share…** (behind **›** if the menu is short), then
   **BlackWater**. If BlackWater isn't in the row, scroll to the end, tap
   **More** and turn it on.
3. Pick the sender (it remembers your last choice) and tap **Send**.

The result:

| Message | Meaning |
|---|---|
| **Saved** | Stored as a transaction |
| **Already saved** | That exact SMS is already in the ledger |
| **Not a transaction** | A promotion, code or notice; nothing stored |
| **Queued on your Mac** | No template for this format yet; run `./bin/ledger generate --db ~/ledger.db` on the Mac, and the running server adds it within a minute |
| **Could not send** | The Mac couldn't be reached; see below |

## Troubleshooting

- **"Unreachable".** The phone and the Mac must be on the same Wi-Fi and
  the server must be running. Use the address the server printed; run
  `hostname` on the Mac if you're unsure of the name.
- **Requests time out.** You probably declined Local Network access:
  **Settings → Privacy & Security → Local Network → BlackWater**.
- **The extension says "Server URL is not set"** although the app has
  it. The App Group differs between the targets (step 5).
- **The extension crashes on Send.** `InboxStore.swift` isn't in the
  extension's target (step 4).
- **An error with 401 or "unauthorized".** The app's token is missing
  or wrong; enter the one the server prints under **⋯ → Mac server…**,
  and **Save & Test** until it says **Connected**.
- **A change in the repo doesn't show up in the app.** Your project uses
  copies of the files (step 2); copy them over and run again.
