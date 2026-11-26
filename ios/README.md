# BlackWater iOS

Manual-share client that POSTs each shared SMS to your Mac's `ledger serve`
endpoint over the LAN. When you get a MoMo/bank SMS, long-press it in
Messages → Share → BlackWater → confirm sender → Send. Real-time. No
cloud, no server on the internet, works on a free Apple Developer account.

Why LAN HTTP instead of iCloud? Apple's free developer tier doesn't
allow the iCloud capability. LAN HTTP has zero capability requirements
and gives you real-time ingest with no sync lag — a strictly better
architecture for a personal POC where your Mac and phone are on the
same Wi-Fi anyway.

## Two-machine architecture

```
[ iPhone / Messages ]
        │
        │  (1) share SMS → BlackWater
        ▼
[ Share Extension ]
        │
        │  (2) POST /ingest → {sender, body, capturedAt}
        ▼
[ Mac: `ledger serve --db ~/ledger.db` ]
        │
        │  (3) fingerprint → spec → normalize → INSERT OR IGNORE
        ▼
[ ~/ledger.db (SQLite) ]
```

The `ledger serve` process must be running on your Mac for the phone to
send anything. Start it in a terminal (see step 4 below) and leave it
running while you use your phone.

## What's in this directory

- `BlackWater/` — the container app: the dashboard (`DashboardView.swift`,
  `Summary.swift`) and the Mac server settings (`ContentView.swift`)
- `BlackWaterShareExtension/` — the share sheet handler that POSTs
- Two `.entitlements` files preconfigured for one App Group
- Extension's `Info.plist` preconfigured for local networking

**No `.xcodeproj` is committed** — you generate it in Xcode following the
steps below.

## Prerequisites

- macOS + Xcode 15+ (SwiftUI `NavigationStack` = iOS 16+ target)
- Free Apple ID is enough. Sideload expires every 7 days.
- Phone and Mac on the same Wi-Fi
- The Go binary built and templates generated (`go run ./cmd/ledger generate ...`)

## First-time setup

### 1. Create the Xcode project

Xcode → **File → New → Project…** → **iOS → App**

- **Product Name**: `BlackWater`
- **Team**: your Apple ID (add one under Xcode → Settings → Accounts if none listed)
- **Organization Identifier**: `com.tylerasa` (or your own reverse-DNS)
- **Interface**: SwiftUI
- **Language**: Swift
- **Storage**: None

Save into `ios/` inside this repo — Xcode will create
`ios/BlackWater/BlackWater.xcodeproj`.

Then delete Xcode's boilerplate `BlackWater/BlackWaterApp.swift` and
`BlackWater/ContentView.swift` from Finder — you'll replace with the
committed ones.

### 2. Wire in the committed Swift sources

In Xcode's Project navigator: right-click `BlackWater` group →
**Add Files to "BlackWater"…** → select these five:
- `BlackWaterApp.swift`
- `ContentView.swift`
- `InboxStore.swift`
- `DashboardView.swift`
- `Summary.swift`

Only `InboxStore.swift` is shared with the extension (step 4); the other
four belong to the BlackWater target alone.

Uncheck "Copy items if needed" (reference the repo files, don't duplicate).
Ensure the **BlackWater** target is checked.

### 3. Add the Share Extension target

**File → New → Target…** → **iOS → Share Extension**
- **Product Name**: `BlackWaterShareExtension`
- Same team
- Activate the scheme when prompted

Delete Xcode's `ShareViewController.swift` and `Info.plist` inside the
new extension folder. Right-click `BlackWaterShareExtension` group →
**Add Files…** → add these from `ios/BlackWaterShareExtension/`:
- `ShareViewController.swift`
- `Info.plist`

Check only **BlackWaterShareExtension** target for these two.

### 4. Critical: shared target membership

Click `InboxStore.swift` in the sidebar → **File Inspector** (right pane)
→ **Target Membership** → tick **BlackWaterShareExtension** too. Both
targets must have this file.

### 5. App Group capability on both targets

For **each** target (do this twice):

1. Select target → **Signing & Capabilities**
2. **+ Capability** → **App Groups**
3. Under Groups, click **+** → add `group.com.tylerasa.blackwater`
   (must match `InboxStore.appGroupID` in `InboxStore.swift`)
4. Xcode may prompt to enable — say yes.

If you're using a different reverse-DNS prefix, change **both** the
Xcode App Group and `InboxStore.appGroupID` to match.

### 6. Container app's Info.plist

Xcode auto-generates the container's Info.plist. You need to add two
keys manually — either directly in the plist editor or via **Signing &
Capabilities → Info** for the container app target:

- `NSAppTransportSecurity` (Dictionary):
  - `NSAllowsLocalNetworking` = YES
- `NSLocalNetworkUsageDescription` (String):
  - "BlackWater talks to your Mac's ledger server on the local network."

Without these, iOS silently blocks connections to `*.local` addresses.

The extension's `Info.plist` already has these committed.

### 7. Deployment target

Both targets → **General** → **Minimum Deployments** → **iOS 16.0**.

### 8. Build and sideload

- Plug your iPhone in, unlock it
- Xcode toolbar → pick your phone in the device dropdown (not sim —
  share extensions don't reliably appear in the simulator's Messages)
- Scheme: **BlackWater**
- Hit **Run** (Cmd-R)

First run will fail with "Untrusted Developer". On the phone:
**Settings → General → VPN & Device Management → your Apple ID → Trust**

Re-launch from Xcode.

## Start the Mac server

In a terminal, wherever the repo is:

```sh
# from the repo root so `templates/templates.json` is found
go run ./cmd/ledger serve --db ~/ledger.db --addr :9090
```

Optional: lock it down with a shared token
```sh
export LEDGER_INGEST_TOKEN=$(openssl rand -hex 16)
go run ./cmd/ledger serve --db ~/ledger.db --addr :9090
# copy the token; paste it into the iOS app Settings later
```

Server prints something like:
```
listening on :9090 (db=/Users/sylvester/ledger.db, specs=24, token=OFF)
reachable from iOS via http://sylvesters-mac.local:9090 (mDNS)
```

Note the `.local` URL — that's what you paste on the phone.

## Configure the iPhone

Open BlackWater on the phone. It opens to the dashboard; tap **…** →
**Mac server…** (or **Set Mac address** on first launch):

1. Paste the server URL exactly as shown by the server output, e.g.
   `http://sylvesters-mac.local:9090`. Some Macs report as
   `sylvesters-macbook-pro.local` etc.
2. If you set a token on the server, paste it in the Bearer token field.
3. Tap **Save & Test**. The Status row should turn green with "Reachable"
   and show `Cached specs: N`.

If it stays red, see Troubleshooting below.

## Verify end-to-end

On phone:
1. Open Messages, long-press any SMS, tap Share
2. Scroll the second row of the share sheet
3. If BlackWater isn't there: tap **More…** at the end of the row and
   toggle it on. iOS hides new extensions until you enable them.
4. Tap BlackWater → confirm sender → **Send**
5. The extension should show "Saved — Recorded as debit" (or similar).
   "Queued on your Mac" means no template can read that message yet;
   it is kept in the DB and added once you run
   `ledger generate --db ~/ledger.db` then
   `ledger ingest --pending --db ~/ledger.db`. A running `ledger serve`
   picks up the new templates within a minute, on its own.

On Mac, the `ledger serve` log should show:
```
serve 2026/08/03 15:00:23 inserted fp=e4afd3dcec sender=MobileMoney
```

Query the DB:
```sh
go run ./cmd/ledger sum --db ~/ledger.db
```

## Troubleshooting

- **"Unreachable" in the container app.** Most likely: phone isn't on the
  same Wi-Fi as the Mac, or `ledger serve` isn't running, or the hostname
  is wrong. Check `ping sylvesters-mac.local` from another machine on the
  LAN; if it fails, the mDNS name is different — use `hostname` on the
  Mac to see the exact name.
- **First launch on phone: "Local Network" permission prompt.** Say yes.
  If you tapped Don't Allow, go to Settings → Privacy & Security → Local
  Network → toggle BlackWater on. Otherwise every request will just time
  out silently.
- **BlackWater doesn't appear in the share sheet.** Tap "More…" at the
  end of the second row and toggle it on. iOS hides new extensions.
- **Extension shows "Server URL is not set".** You configured it in the
  container app but the extension isn't reading it — App Group ID
  mismatch. Both targets must have `group.com.tylerasa.blackwater` in
  Signing & Capabilities, and `InboxStore.appGroupID` must match.
- **Extension crashes on Send.** InboxStore.swift target membership isn't
  set for the extension. Re-check step 4.
- **Server logs "inserted" but I don't see it in `ledger sum`.** Same
  DB file? The server used `--db ~/ledger.db`; make sure your query is
  the same path.
- **Free Apple ID reminder**: app expires and needs re-running from
  Xcode every 7 days. Paid Developer Program bumps that to 1 year.

## Renaming for your own bundle ID

If you're not `com.tylerasa`, grep-and-replace the reverse-DNS in these
places:

1. Both targets' Bundle Identifiers (Signing & Capabilities)
2. Both targets' App Group ID (Signing & Capabilities → App Groups)
3. `InboxStore.appGroupID` in `ios/BlackWater/InboxStore.swift`

All three must match.
