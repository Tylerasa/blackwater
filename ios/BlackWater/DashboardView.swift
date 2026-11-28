//  DashboardView.swift
//
//  The app's main screen: balance, a daily bar chart you can scrub with a
//  finger, this month's totals, accounts and recent transactions. It reads
//  GET /api/summary from `ledger serve` on the Mac, the same data as the
//  web dashboard at the server's address, and draws the same design.

import SwiftUI
import UIKit

struct DashboardView: View {
    @State private var summary: Summary?
    @State private var loadError: String?
    @State private var selected: Int?
    @State private var heroCountsDown = false
    @State private var lastHero: Int64?
    @State private var showSettings = false
    @State private var resetTask: Task<Void, Never>?
    @State private var openTransaction: TransactionRef?
    @State private var openList: ListTarget?
    @AppStorage("blackwater.demo") private var demo = false
    @AppStorage("blackwater.range") private var range = "1m"

    var body: some View {
        ScrollView {
            VStack(spacing: 0) {
                panel
                sheet
            }
        }
        .scrollIndicators(.hidden)
        .background(
            VStack(spacing: 0) {
                Palette.panel
                Palette.sheet
            }
            .ignoresSafeArea()
        )
        .refreshable { await load() }
        .task(id: "\(demo)-\(range)") { await poll() }
        .sheet(isPresented: $showSettings, onDismiss: { Task { await load() } }) {
            ContentView()
        }
        .sheet(item: $openTransaction, onDismiss: { Task { await load() } }) { ref in
            TransactionView(id: ref.id, demo: demo)
        }
        .sheet(item: $openList, onDismiss: { Task { await load() } }) { target in
            TransactionsListView(target: target, demo: demo)
        }
        .preferredColorScheme(.dark)
    }

    // MARK: - Data

    /// Load now, then every 20 seconds — skipping a refresh while a finger
    /// is on the chart so the bars don't shift under it.
    private func poll() async {
        await load()
        while !Task.isCancelled {
            try? await Task.sleep(nanoseconds: 20_000_000_000)
            if selected == nil { await load() }
        }
    }

    private func load() async {
        guard !InboxStore.serverURL.isEmpty else {
            summary = nil
            loadError = nil
            return
        }
        do {
            let s = try await InboxStore.summary(range: range, demo: demo)
            summary = s
            loadError = nil
            if let i = selected, i >= s.days.count { selected = nil }
        } catch {
            loadError = error.localizedDescription
        }
    }

    /// The day the hero, legend and tooltip describe: the scrubbed day, or today.
    private var focusDay: Summary.Day? {
        guard let days = summary?.days, !days.isEmpty else { return nil }
        return days[min(selected ?? days.count - 1, days.count - 1)]
    }

    private var heroValue: Int64? {
        selected == nil ? summary?.balance : focusDay?.balance
    }

    private func select(_ i: Int?) {
        resetTask?.cancel()
        guard i != selected else { return }
        if i != nil { Haptics.tick() }
        withAnimation(.spring(response: 0.3, dampingFraction: 0.9)) { selected = i }
    }

    /// A tap on a bar (not a drag) lists what's in it.
    private func openBar(_ s: Summary, _ i: Int) {
        guard s.days.indices.contains(i) else { return }
        select(nil)
        let d = s.days[i]
        openList = ListTarget(title: Dates.bar(d, bucket: s.bucket, long: true), from: d.date, to: d.to ?? d.date)
    }

    /// After a finger lifts, hold the scrubbed day briefly, then go back to today.
    private func scheduleReset() {
        resetTask?.cancel()
        resetTask = Task {
            try? await Task.sleep(nanoseconds: 1_600_000_000)
            if !Task.isCancelled { select(nil) }
        }
    }

    // MARK: - Dark panel

    private var panel: some View {
        VStack(alignment: .leading, spacing: 0) {
            header.padding(.bottom, 22)
            Text("Your money")
                .font(.system(size: 19, weight: .medium))
                .padding(.bottom, 4)
            hero.frame(minHeight: 58, alignment: .leading)
            meta.padding(.top, 8).padding(.bottom, 18)
            legend.padding(.bottom, 14)
            rangePicker.padding(.bottom, 14)
            Group {
                if let s = summary {
                    BalanceChart(days: s.days, bucket: s.bucket, selected: selected, onSelect: select, onEnd: scheduleReset,
                                 onTap: { i in openBar(s, i) })
                } else {
                    Color.clear
                }
            }
            .frame(height: 200)
            HStack {
                Text(axisStart)
                Spacer()
                Text("Today")
            }
            .font(.system(size: 13))
            .monospacedDigit()
            .foregroundStyle(Palette.onPanelMuted)
            .padding(.top, 10)
            .padding(.bottom, 20)
            pills
        }
        .foregroundStyle(Palette.onPanel)
        .padding(.horizontal, 16)
        .padding(.top, 14)
        .padding(.bottom, 44)
        .background(Palette.panel)
        .onChange(of: heroValue) { new in
            if let new, let old = lastHero { heroCountsDown = new < old }
            lastHero = new
        }
    }

    private var header: some View {
        HStack(spacing: 12) {
            Image(systemName: "person.fill")
                .font(.system(size: 15))
                .foregroundStyle(Palette.accent)
                .frame(width: 36, height: 36)
                .background(Palette.panelRaised, in: Circle())
                .accessibilityHidden(true)
            Text("BlackWater").font(.system(size: 16, weight: .semibold))
            if summary?.sample == true {
                Text("Sample data")
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(Palette.accent)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(Palette.badge, in: Capsule())
            }
            Spacer()
            Menu {
                Toggle("Show sample data", isOn: $demo)
                Button { Task { await load() } } label: { Label("Refresh", systemImage: "arrow.clockwise") }
                Button { showSettings = true } label: { Label("Mac server…", systemImage: "desktopcomputer") }
            } label: {
                Image(systemName: "ellipsis")
                    .font(.system(size: 16, weight: .bold))
                    .foregroundStyle(Palette.onPanel)
                    .frame(width: 36, height: 36)
                    .background(Palette.panelRaised, in: Circle())
            }
            .accessibilityLabel("Menu")
        }
    }

    @ViewBuilder private var hero: some View {
        if let v = heroValue {
            let text = Money.string(v)
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(text)
                    .font(.system(size: text.count > 10 ? 40 : 48, weight: .bold))
                    .tracking(-0.8)
                    .contentTransition(.numericText(countsDown: heroCountsDown))
                    .lineLimit(1)
                    .minimumScaleFactor(0.6)
                Text("GHS").font(.system(size: 22, weight: .semibold))
            }
            .foregroundStyle(Palette.accent)
            .accessibilityElement(children: .combine)
        } else {
            Text(summary == nil ? " " : "No balance yet")
                .font(.system(size: 22, weight: .semibold))
                .foregroundStyle(Palette.onPanelMuted)
        }
    }

    private var meta: some View {
        HStack(spacing: 10) {
            if let s = summary, let change = s.change, let balance = s.balance {
                ChangeBadge(change: change, balance: balance)
            }
            Text(dateLabel)
                .font(.system(size: 14))
                .foregroundStyle(Palette.onPanel.opacity(0.85))
        }
        .frame(minHeight: 26)
    }

    private var dateLabel: String {
        if selected != nil, let d = focusDay { return Dates.bar(d, bucket: summary?.bucket, long: true) }
        return summary == nil ? "" : Dates.long(Date())
    }

    private var axisStart: String {
        guard let s = summary, let first = s.days.first, let date = Dates.day(first.date) else { return "" }
        return s.bucket == "month" ? Dates.monthYear(date) : Dates.short(date)
    }

    private struct RangeOption: Identifiable {
        let id: String
        let label: String
    }
    private static let ranges = [
        RangeOption(id: "1m", label: "1M"), RangeOption(id: "3m", label: "3M"),
        RangeOption(id: "1y", label: "1Y"), RangeOption(id: "all", label: "All"),
    ]

    private var rangePicker: some View {
        HStack(spacing: 4) {
            ForEach(Self.ranges) { option in
                let on = range == option.id
                Button(option.label) {
                    guard !on else { return }
                    select(nil)
                    range = option.id
                }
                .font(.system(size: 13, weight: .semibold))
                .foregroundStyle(on ? Palette.accent : Palette.onPanelMuted)
                .padding(.horizontal, 12)
                .padding(.vertical, 6)
                .background(on ? Palette.panelRaised : Color.clear, in: Capsule())
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Chart range")
    }

    private var legend: some View {
        VStack(alignment: .leading, spacing: 6) {
            legendRow(Palette.bar, "Balance", focusDay?.balance.map { "GHS " + Money.string($0) } ?? "–")
            legendRow(Palette.spent, "Spent",
                      (focusDay.map { "GHS " + Money.string($0.out) } ?? "–") + (selected == nil && focusDay != nil ? currentBar : ""))
        }
        .font(.system(size: 14))
    }

    /// How the legend names the latest bar when nothing is selected.
    private var currentBar: String {
        switch summary?.bucket {
        case "week": return " this week"
        case "month": return " this month"
        default: return " today"
        }
    }

    private func legendRow(_ color: Color, _ label: String, _ value: String) -> some View {
        HStack(spacing: 8) {
            Circle().fill(color).frame(width: 10, height: 10)
            Text(label)
            Text(value).foregroundStyle(Palette.onPanelMuted).monospacedDigit()
        }
        .accessibilityElement(children: .combine)
    }

    private var pills: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                if let s = summary {
                    let totals = s.period ?? s.month
                    let label = periodLabel(s)
                    let from = (s.period ?? s.month).from
                    pill("Spent \(label)", totals.out) { openList = ListTarget(title: "Spent \(label)", from: from, kind: "out") }
                    pill("Received", totals.in) { openList = ListTarget(title: "Received \(label)", from: from, kind: "in") }
                    pill("Charges", totals.fees) { openList = ListTarget(title: "Charges \(label)", from: from, kind: "fees") }
                    pill("Between your accounts", totals.moved ?? 0) {
                        openList = ListTarget(title: "Between your accounts \(label)", from: from, kind: "moved")
                    }
                }
            }
            .padding(.horizontal, 16)
        }
        .padding(.horizontal, -16)
    }

    private func periodLabel(_ s: Summary) -> String {
        guard let period = s.period else {
            return "in " + (Dates.day(s.month.from).map(Dates.monthName) ?? "")
        }
        switch s.range {
        case "3m": return "in 3 months"
        case "1y": return "in 12 months"
        case "all": return "since " + (Dates.day(period.from).map { Dates.monthYear($0) } ?? "")
        default: return "in 30 days"
        }
    }

    private func pill(_ label: String, _ value: Int64, open: @escaping () -> Void) -> some View {
        Button(action: open) {
            (Text(label + " ").foregroundColor(Palette.onPanel)
                + Text("GHS " + Money.string(value)).foregroundColor(Palette.accent))
                .font(.system(size: 13.5, weight: .semibold))
                .padding(.horizontal, 13)
                .padding(.vertical, 9)
                .background(Palette.pill, in: Capsule())
        }
        .buttonStyle(.plain)
        .accessibilityHint("Lists these transactions")
    }

    // MARK: - White sheet

    private var sheet: some View {
        VStack(alignment: .leading, spacing: 0) {
            if InboxStore.serverURL.isEmpty {
                Notice(text: "Connect BlackWater to the `ledger serve` running on your Mac to see your ledger here.")
                Button("Set Mac address") { showSettings = true }
                    .buttonStyle(.borderedProminent)
                    .tint(Palette.moneyIn)
                    .padding(.bottom, 16)
            }
            if let e = loadError {
                Notice(text: e, isError: true)
            }
            if let s = summary {
                if s.pending > 0 {
                    Notice(text: "\(s.pending) message\(s.pending == 1 ? " is" : "s are") waiting for a template. On your Mac, from the blackwater folder, run `./bin/ledger generate --db \(s.dbPath ?? "<path to your ledger.db>")`. `ledger serve` picks up the new templates by itself within a minute.")
                }
                let month = Dates.day(s.month.from).map(Dates.monthName) ?? ""
                SectionTitle("Accounts")
                VStack(spacing: 8) {
                    if s.accounts.isEmpty {
                        EmptyText(s.count > 0
                            ? "No message has stated a balance yet."
                            : "No transactions yet. Share a MoMo or bank SMS from Messages, or turn on Show sample data in the menu.")
                    }
                    ForEach(s.accounts) { a in
                        Button { openList = ListTarget(title: a.name, account: a.id) } label: { AccountCard(account: a, month: month) }
                            .buttonStyle(.plain)
                            .accessibilityHint("Lists this account's transactions")
                    }
                }
                .padding(.bottom, 18)
                HStack(alignment: .firstTextBaseline) {
                    SectionTitle("Recent")
                    Spacer()
                    Button("See all") { openList = ListTarget(title: "All transactions") }
                        .font(.system(size: 14, weight: .semibold))
                        .foregroundStyle(Palette.moneyIn)
                        .underline()
                        .padding(.trailing, 4)
                }
                VStack(spacing: 8) {
                    if s.recent.isEmpty { EmptyText("Nothing yet.") }
                    ForEach(Array(s.recent.enumerated()), id: \.offset) { entry in
                        if let id = entry.element.id, id > 0 {
                            Button { openTransaction = TransactionRef(id: id) } label: { ItemCard(item: entry.element) }
                                .buttonStyle(.plain)
                                .accessibilityHint("Opens the transaction")
                        } else {
                            ItemCard(item: entry.element)
                        }
                    }
                }
                .padding(.bottom, 18)
                DisclosureGroup("Chart as a table") { DailyTable(days: s.days, bucket: s.bucket) }
                    .font(.system(size: 14, weight: .semibold))
                    .tint(Palette.inkMuted)
                    .foregroundStyle(Palette.inkMuted)
            } else if loadError == nil && !InboxStore.serverURL.isEmpty {
                ProgressView().tint(Palette.inkMuted).frame(maxWidth: .infinity).padding(.vertical, 40)
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, 22)
        .padding(.bottom, 28)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Palette.sheet, in: TopRounded(radius: 28))
        .padding(.top, -16)
        .environment(\.colorScheme, .light)
    }
}

/// Which transaction the detail sheet shows.
private struct TransactionRef: Identifiable {
    let id: Int64
}

// MARK: - Chart

/// One bar per day, week or month: the balance at its end, with the money
/// spent in it as the darker base, separated by a 2px gap in the panel colour.
private struct BalanceChart: View {
    let days: [Summary.Day]
    let bucket: String?
    let selected: Int?
    let onSelect: (Int?) -> Void
    let onEnd: () -> Void
    let onTap: (Int) -> Void

    var body: some View {
        GeometryReader { geo in
            let g = ChartGeometry(size: geo.size, days: days)
            ZStack(alignment: .topLeading) {
                Canvas { ctx, _ in draw(&ctx, g) }
                if let i = selected, i < days.count { tooltip(i, g) }
            }
            .contentShape(Rectangle())
            .gesture(
                DragGesture(minimumDistance: 0)
                    .onChanged { onSelect(g.index(at: $0.location.x)) }
                    .onEnded { v in
                        // Barely moved: a tap, which opens the bar's transactions.
                        if abs(v.translation.width) < 8 && abs(v.translation.height) < 8, let i = g.index(at: v.location.x) {
                            onTap(i)
                        } else {
                            onEnd()
                        }
                    }
            )
        }
        .accessibilityElement()
        .accessibilityLabel("Balance at the end of each bar, with money spent in it")
        .accessibilityValue(accessibilityValue)
        .accessibilityHint("Swipe up or down to move between bars")
        .accessibilityAction(named: "Show transactions") { onTap(selected ?? days.count - 1) }
        .accessibilityAdjustableAction { direction in
            let cur = selected ?? days.count - 1
            switch direction {
            case .increment: onSelect(min(cur + 1, days.count - 1))
            case .decrement: onSelect(max(cur - 1, 0))
            @unknown default: break
            }
        }
    }

    private var accessibilityValue: String {
        guard !days.isEmpty else { return "No data" }
        let d = days[selected ?? days.count - 1]
        let date = Dates.bar(d, bucket: bucket, long: true)
        let balance = d.balance.map { "balance GHS " + Money.string($0) } ?? "no balance"
        return "\(date): \(balance), spent GHS \(Money.string(d.out)), received GHS \(Money.string(d.in))"
    }

    private func draw(_ ctx: inout GraphicsContext, _ g: ChartGeometry) {
        for (i, d) in days.enumerated() where d.balance != nil || d.out > 0 {
            let x = g.left(i)
            let hb = g.y(d.balance ?? 0)
            let hs = g.y(min(d.out, max(d.balance ?? 0, d.out)))
            let top = max(hb, hs)
            let on = i == selected
            let bar = on ? Palette.barSelected : Palette.bar
            let spent = on ? Palette.spentSelected : Palette.spent
            if hs > 0 && top - hs > 4 {
                ctx.fill(Path(CGRect(x: x, y: g.h - hs, width: g.bw, height: hs)), with: .color(spent))
                ctx.fill(column(x, g.bw, g.h - top, g.h - hs - 2), with: .color(bar))
            } else if hs > 0 {
                ctx.fill(column(x, g.bw, g.h - max(hs, 2), g.h), with: .color(spent))
            } else {
                ctx.fill(column(x, g.bw, g.h - max(hb, 2), g.h), with: .color(bar))
            }
        }
        if let i = selected, i < days.count {
            let c = CGPoint(x: g.center(i), y: g.top(i))
            let ring = Path(ellipseIn: CGRect(x: c.x - 7, y: c.y - 7, width: 14, height: 14))
            ctx.fill(ring, with: .color(Palette.panel))
            ctx.stroke(ring, with: .color(Palette.barSelected), lineWidth: 2.5)
        }
    }

    /// A column with a rounded top (the data end) and a square base.
    private func column(_ x: CGFloat, _ w: CGFloat, _ top: CGFloat, _ bottom: CGFloat) -> Path {
        let r = max(0, min(4, w / 2, bottom - top))
        var p = Path()
        p.move(to: CGPoint(x: x, y: bottom))
        p.addLine(to: CGPoint(x: x, y: top + r))
        p.addQuadCurve(to: CGPoint(x: x + r, y: top), control: CGPoint(x: x, y: top))
        p.addLine(to: CGPoint(x: x + w - r, y: top))
        p.addQuadCurve(to: CGPoint(x: x + w, y: top + r), control: CGPoint(x: x + w, y: top))
        p.addLine(to: CGPoint(x: x + w, y: bottom))
        p.closeSubpath()
        return p
    }

    private func tooltip(_ i: Int, _ g: ChartGeometry) -> some View {
        let d = days[i]
        let net = d.in - d.out
        let date = Dates.bar(d, bucket: bucket)
        return (Text(date + " · ").foregroundColor(Palette.onPanelMuted)
            + Text(net == 0 ? "no change" : Money.signed(net)).foregroundColor(Palette.accent).bold())
            .font(.system(size: 13, weight: .medium))
            .monospacedDigit()
            .padding(.horizontal, 10)
            .padding(.vertical, 5)
            .background(Palette.tooltip, in: RoundedRectangle(cornerRadius: 8))
            .fixedSize()
            .position(x: min(max(g.center(i), 80), g.w - 80), y: max(g.top(i) - 30, 16))
            .allowsHitTesting(false)
    }
}

private struct ChartGeometry {
    let w: CGFloat, h: CGFloat, slot: CGFloat, bw: CGFloat
    let days: [Summary.Day]
    let maxValue: CGFloat

    init(size: CGSize, days: [Summary.Day]) {
        self.days = days
        w = size.width
        h = size.height
        slot = days.isEmpty ? 0 : w / CGFloat(days.count)
        bw = max(1, min(24, slot - max(2, slot * 0.3)))
        let m = days.map { max($0.balance ?? 0, $0.out) }.max() ?? 0
        maxValue = max(1, CGFloat(m) * 1.06)
    }

    func y(_ v: Int64) -> CGFloat { CGFloat(v) / maxValue * h }
    func left(_ i: Int) -> CGFloat { CGFloat(i) * slot + (slot - bw) / 2 }
    func center(_ i: Int) -> CGFloat { CGFloat(i) * slot + slot / 2 }
    func top(_ i: Int) -> CGFloat {
        let d = days[i]
        return h - max(y(max(d.balance ?? 0, d.out)), 2)
    }
    func index(at x: CGFloat) -> Int? {
        guard !days.isEmpty, slot > 0 else { return nil }
        return min(max(Int(x / slot), 0), days.count - 1)
    }
}

// MARK: - Pieces

private struct ChangeBadge: View {
    let change: Summary.Change
    let balance: Int64

    var body: some View {
        let up = change.amount >= 0
        let base = balance - change.amount
        let days = Dates.day(change.since).map { max(0, Int(Date().timeIntervalSince($0) / 86_400 + 0.5)) } ?? 0
        let figure = base > 0
            ? (up ? "+" : "−") + String(format: "%.1f%%", abs(Double(change.amount) / Double(base) * 100))
            : Money.signed(change.amount)
        HStack(spacing: 5) {
            Image(systemName: up ? "arrow.up.circle.fill" : "arrow.down.circle.fill")
            Text("\(figure) · \(days < 60 ? "\(days)d" : "\(Int((Double(days) / 30.44).rounded()))mo")").monospacedDigit()
        }
        .font(.system(size: 14, weight: .semibold))
        .foregroundStyle(up ? Palette.accent : Palette.down)
        .padding(.leading, 6)
        .padding(.trailing, 9)
        .padding(.vertical, 4)
        .background(Palette.badge, in: RoundedRectangle(cornerRadius: 7))
        .fixedSize()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(up ? "Up" : "Down") \(Money.signed(change.amount)) in \(days) days")
    }
}

private struct AccountCard: View {
    let account: Summary.Account
    let month: String

    var body: some View {
        let look = AccountLook.of(account)
        HStack(spacing: 12) {
            Text(look.monogram)
                .font(.system(size: 14, weight: .bold))
                .foregroundStyle(look.text)
                .frame(width: 40, height: 40)
                .background(look.fill, in: Circle())
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(account.name).font(.system(size: 15, weight: .semibold)).foregroundStyle(Palette.ink)
                Text("Updated " + (Dates.instant(account.asOf).map(Dates.short) ?? ""))
                    .font(.system(size: 13)).foregroundStyle(Palette.inkMuted)
            }
            .lineLimit(1)
            Spacer(minLength: 8)
            VStack(alignment: .trailing, spacing: 2) {
                Text("GHS " + Money.string(account.balance))
                    .font(.system(size: 16, weight: .bold)).foregroundStyle(Palette.moneyIn)
                Text((account.monthChange >= 0 ? "↑ " : "↓ ") + Money.string(abs(account.monthChange)) + " in " + month)
                    .font(.system(size: 12)).foregroundStyle(Palette.inkMuted)
            }
            .monospacedDigit()
        }
        .cardStyle()
        .accessibilityElement(children: .combine)
    }
}

struct ItemCard: View {
    let item: Summary.Item

    var body: some View {
        let isIn = item.direction == "credit"
        let who = item.counterparty.isEmpty
            ? (item.direction == "fee" ? "Fee" : isIn ? "Money received" : "Payment")
            : item.counterparty
        let when = Dates.instant(item.time).map { Dates.time($0) + " · " } ?? ""
        let isFee = item.direction == "fee"
        let transfer = item.transfer == true
        let excluded = item.excluded == true
        let route = isIn
            ? (item.transferWith ?? "your account") + " → " + item.account
            : item.account + " → " + (item.transferWith ?? "your account")
        let flag = excluded ? "Not counted · " : (item.duplicateOf ?? 0) > 0 ? "Possible duplicate · " : ""
        HStack(spacing: 12) {
            // A white circle with a hairline ring and one bold glyph.
            Image(systemName: transfer ? "arrow.left.arrow.right" : isFee ? "percent" : isIn ? "arrow.down" : "arrow.up")
                .font(.system(size: 18, weight: .semibold))
                .foregroundStyle(Palette.ink)
                .frame(width: 44, height: 44)
                .background(Circle().fill(.white))
                .overlay(Circle().strokeBorder(Palette.ring, lineWidth: 1.5))
                .accessibilityLabel(transfer ? "Transfer between your accounts" : isFee ? "Charge" : isIn ? "Received" : "Sent")
            VStack(alignment: .leading, spacing: 2) {
                Text(who).font(.system(size: 15, weight: .semibold)).foregroundStyle(Palette.ink)
                (Text(flag).foregroundColor(Color(hex: 0x8A5A00)).fontWeight(.semibold)
                    + Text(when + (transfer ? "Transfer · " + route : item.account)).foregroundColor(Palette.inkMuted))
                    .font(.system(size: 13))
            }
            .lineLimit(1)
            Spacer(minLength: 8)
            VStack(alignment: .trailing, spacing: 2) {
                Text((transfer ? "" : isIn ? "+" : "−") + Money.string(item.amount))
                    .font(.system(size: 16, weight: .bold))
                    .strikethrough(excluded)
                    .foregroundStyle(excluded ? Palette.inkFaint : transfer ? Palette.inkMuted : isIn ? Palette.moneyIn : Palette.ink)
                if item.fee + item.tax > 0 {
                    Text("fee " + Money.string(item.fee + item.tax))
                        .font(.system(size: 12)).foregroundStyle(Palette.inkMuted)
                }
            }
            .monospacedDigit()
        }
        .cardStyle()
        .accessibilityElement(children: .combine)
    }
}

/// An account's circle: its own colour with a monogram (not the bank's logo).
/// Shades are deep enough for white text to read.
struct AccountLook {
    let fill: Color
    let text: Color
    let monogram: String

    static func of(_ a: Summary.Account) -> AccountLook { of(id: a.id, name: a.name) }

    static func of(id: String, name: String) -> AccountLook {
        switch id {
        case "MTNMOMO": return AccountLook(fill: Color(hex: 0xFFCB05), text: Color(hex: 0x1B1B1B), monogram: "M")
        case "ECOBANK": return AccountLook(fill: Color(hex: 0x0A5AA8), text: .white, monogram: "E")
        case "FIDELITY": return AccountLook(fill: Color(hex: 0x1F3A7A), text: .white, monogram: "F")
        case "GTBANK": return AccountLook(fill: Color(hex: 0xC8460C), text: .white, monogram: "GT")
        case "CALBANK": return AccountLook(fill: Color(hex: 0x0F6E5A), text: .white, monogram: "C")
        case "ABSA": return AccountLook(fill: Color(hex: 0xDC0032), text: .white, monogram: "A")
        case "TELECELCASH": return AccountLook(fill: Color(hex: 0xD0001A), text: .white, monogram: "T")
        case "ATMONEY": return AccountLook(fill: Color(hex: 0x1A4FA0), text: .white, monogram: "AT")
        default: return AccountLook(fill: Color(hex: 0xE3E6DC), text: Palette.ink, monogram: String(name.prefix(1)))
        }
    }
}

/// The chart's values as rows, newest first, so nothing depends on scrubbing.
private struct DailyTable: View {
    let days: [Summary.Day]
    let bucket: String?

    var body: some View {
        Grid(alignment: .trailing, horizontalSpacing: 8, verticalSpacing: 7) {
            GridRow {
                Text(bucket == "month" ? "Month" : bucket == "week" ? "Week" : "Day").gridColumnAlignment(.leading)
                Text("Balance")
                Text("In")
                Text("Out")
                Text("Charges")
            }
            .font(.system(size: 12, weight: .semibold))
            .foregroundStyle(Palette.inkFaint)
            ForEach(days.reversed(), id: \.date) { d in
                Divider().gridCellUnsizedAxes(.horizontal)
                GridRow {
                    Text(Dates.bar(d, bucket: bucket))
                    Text(d.balance.map(Money.string) ?? "–")
                    Text(d.in > 0 ? Money.string(d.in) : "–")
                    Text(d.out > 0 ? Money.string(d.out) : "–")
                    Text((d.fees ?? 0) > 0 ? Money.string(d.fees ?? 0) : "–")
                }
                .font(.system(size: 13))
                .foregroundStyle(Palette.ink)
            }
        }
        .monospacedDigit()
        .padding(.top, 8)
    }
}

private struct Notice: View {
    let text: String
    var isError = false

    var body: some View {
        Text(.init(text))
            .font(.system(size: 14))
            .foregroundStyle(isError ? Palette.errorInk : Palette.noticeInk)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 14)
            .padding(.vertical, 12)
            .background(isError ? Palette.error : Palette.notice, in: RoundedRectangle(cornerRadius: 16))
            .padding(.bottom, 16)
    }
}

private struct SectionTitle: View {
    let text: String
    init(_ text: String) { self.text = text }

    var body: some View {
        Text(text.uppercased())
            .font(.system(size: 12, weight: .bold))
            .tracking(1.2)
            .foregroundStyle(Palette.inkFaint)
            .padding(.horizontal, 4)
            .padding(.top, 8)
            .padding(.bottom, 10)
            .accessibilityAddTraits(.isHeader)
    }
}

private struct EmptyText: View {
    let text: String
    init(_ text: String) { self.text = text }

    var body: some View {
        Text(text)
            .font(.system(size: 14))
            .foregroundStyle(Palette.inkMuted)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 4)
            .padding(.bottom, 12)
    }
}

private extension View {
    func cardStyle() -> some View {
        padding(.horizontal, 14)
            .padding(.vertical, 12)
            .background(Palette.card, in: RoundedRectangle(cornerRadius: 16))
    }
}

private struct TopRounded: Shape {
    let radius: CGFloat

    nonisolated func path(in rect: CGRect) -> Path {
        Path(UIBezierPath(roundedRect: rect, byRoundingCorners: [.topLeft, .topRight],
                          cornerRadii: CGSize(width: radius, height: radius)).cgPath)
    }
}

private enum Haptics {
    static let generator = UISelectionFeedbackGenerator()
    static func tick() { generator.selectionChanged() }
}

/// Same tokens as the web dashboard (cmd/ledger/web/index.html). The bar
/// pair was checked for colour-blind separation against the panel colour.
enum Palette {
    static let panel = Color(hex: 0x172718)
    static let panelRaised = Color(hex: 0x24382A)
    static let accent = Color(hex: 0x78E06E)
    static let onPanel = Color(hex: 0xF1F5EE)
    static let onPanelMuted = Color(hex: 0xA3B3A0)
    static let bar = Color(hex: 0x4CAD43)
    static let spent = Color(hex: 0x406F20)
    static let barSelected = Color(hex: 0xE9F4E4)
    static let spentSelected = Color(hex: 0x9CC394)
    static let pill = Color(hex: 0x425A45)
    static let badge = Color(hex: 0x20402A)
    static let down = Color(hex: 0xF2A88F)
    static let tooltip = Color(hex: 0x0E1A0F)
    static let sheet = Color(hex: 0xFDFDFB)
    static let card = Color(hex: 0xF4F5ED)
    static let ink = Color(hex: 0x17211A)
    static let inkMuted = Color(hex: 0x6B7669)
    static let inkFaint = Color(hex: 0x8F998D)
    static let moneyIn = Color(hex: 0x206123)
    static let ring = Color(hex: 0xD9DCD2)
    static let notice = Color(hex: 0xFBF3DF)
    static let noticeInk = Color(hex: 0x5B4615)
    static let error = Color(hex: 0xFDE8E3)
    static let errorInk = Color(hex: 0x7A2615)
}

extension Color {
    init(hex: UInt32) {
        self.init(red: Double((hex >> 16) & 0xFF) / 255,
                  green: Double((hex >> 8) & 0xFF) / 255,
                  blue: Double(hex & 0xFF) / 255)
    }
}

#Preview {
    DashboardView()
}
