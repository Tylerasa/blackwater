//  TransactionsListView.swift
//
//  Every transaction in one of the dashboard's groups — a chart bar's
//  dates, an account, or the kind behind a pill — newest first under day
//  headings, with chips to narrow it to spent, received, charges or
//  transfers. Reads GET /api/transactions page by page; tapping a row
//  pushes its transaction view.

import SwiftUI

struct TransactionsListView: View {
    @State var target: ListTarget
    let demo: Bool

    @Environment(\.dismiss) private var dismiss
    @State private var items: [Summary.Item] = []
    @State private var count = 0
    @State private var totals: Summary.Totals?
    @State private var next: Int?
    @State private var loading = false
    @State private var loadError: String?

    private static let kinds: [(String?, String)] = [(nil, "All"), ("out", "Spent"), ("in", "Received"), ("fees", "Charges"), ("moved", "Transfers")]

    var body: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    header
                    rows
                        .padding(.horizontal, 16)
                        .padding(.top, 16)
                        .padding(.bottom, 28)
                }
            }
            .background(Palette.sheet.ignoresSafeArea())
            .toolbar(.hidden, for: .navigationBar)
            .navigationDestination(for: Int64.self) { id in
                TransactionView(id: id, demo: demo, closeIcon: "arrow.left")
                    .toolbar(.hidden, for: .navigationBar)
            }
        }
        .environment(\.colorScheme, .light)
        .task(id: target.kind) { await load(reset: true) }
    }

    // MARK: Header

    private var header: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button { dismiss() } label: {
                Image(systemName: "xmark")
                    .font(.system(size: 17, weight: .semibold))
                    .foregroundStyle(Palette.ink)
                    .frame(width: 44, height: 44)
                    .background(Circle().fill(.white))
                    .shadow(color: Palette.panel.opacity(0.18), radius: 9, y: 4)
            }
            .accessibilityLabel("Close")
            .padding(.bottom, 18)

            Text(target.title)
                .font(.system(size: 26, weight: .bold))
                .foregroundStyle(Palette.ink)
                .accessibilityAddTraits(.isHeader)
            Text(summaryLine)
                .font(.system(size: 15))
                .foregroundStyle(Palette.inkMuted)
                .monospacedDigit()
                .padding(.top, 4)
                .padding(.bottom, 14)

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(Self.kinds, id: \.1) { kind, label in
                        let on = target.kind == kind
                        Button(label) { target.kind = kind }
                            .font(.system(size: 14, weight: .semibold))
                            .foregroundStyle(on ? .white : Palette.inkMuted)
                            .padding(.horizontal, 14)
                            .padding(.vertical, 7)
                            .background(on ? Color(hex: 0x173F1E) : .white, in: Capsule())
                            .overlay(Capsule().strokeBorder(on ? Color.clear : Color(hex: 0xDCDFD5), lineWidth: 1.5))
                            .accessibilityAddTraits(on ? .isSelected : [])
                    }
                }
                .padding(.horizontal, 16)
            }
            .padding(.horizontal, -16)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 16)
        .padding(.top, 14)
        .padding(.bottom, 18)
        .background(Palette.card)
    }

    private var summaryLine: String {
        guard let t = totals else { return " " }
        let n = "\(count) transaction\(count == 1 ? "" : "s")"
        switch target.kind {
        case "out": return "\(n) · GHS \(Money.string(t.out)) spent"
        case "in": return "\(n) · GHS \(Money.string(t.in)) received"
        case "fees": return "\(n) · GHS \(Money.string(t.fees)) in charges"
        case "moved": return "\(n) · GHS \(Money.string(t.moved ?? 0)) moved"
        default: return "\(n) · GHS \(Money.string(t.out)) spent · GHS \(Money.string(t.in)) received"
        }
    }

    // MARK: Rows

    /// Items under day headings, in list order.
    private var sections: [(String, [Summary.Item])] {
        var out: [(String, [Summary.Item])] = []
        for item in items {
            let heading = Dates.instant(item.time).map(Self.dayHeading) ?? "Undated"
            if out.last?.0 == heading { out[out.count - 1].1.append(item) } else { out.append((heading, [item])) }
        }
        return out
    }

    private static func dayHeading(_ d: Date) -> String {
        let cal = Calendar.current
        if cal.isDateInToday(d) { return "Today" }
        if cal.isDateInYesterday(d) { return "Yesterday" }
        let sameYear = cal.component(.year, from: d) == cal.component(.year, from: Date())
        return sameYear
            ? d.formatted(.dateTime.weekday(.abbreviated).day().month(.abbreviated))
            : d.formatted(.dateTime.weekday(.abbreviated).day().month(.abbreviated).year())
    }

    @ViewBuilder private var rows: some View {
        LazyVStack(alignment: .leading, spacing: 8) {
            if let e = loadError {
                Text(e).font(.system(size: 14)).foregroundStyle(Palette.errorInk)
            } else if !loading && items.isEmpty {
                Text("No transactions here.").font(.system(size: 14)).foregroundStyle(Palette.inkMuted)
            }
            ForEach(Array(sections.enumerated()), id: \.offset) { _, section in
                Text(section.0)
                    .font(.system(size: 13, weight: .bold))
                    .foregroundStyle(Palette.inkFaint)
                    .padding(.horizontal, 4)
                    .padding(.top, 10)
                    .accessibilityAddTraits(.isHeader)
                ForEach(Array(section.1.enumerated()), id: \.offset) { _, item in
                    if let id = item.id, id > 0 {
                        NavigationLink(value: id) { ItemCard(item: item) }.buttonStyle(.plain)
                    } else {
                        ItemCard(item: item)
                    }
                }
            }
            if next != nil {
                ProgressView()
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 16)
                    .onAppear { Task { await load(reset: false) } }
            }
        }
    }

    private func load(reset: Bool) async {
        guard !loading else { return }
        loading = true
        defer { loading = false }
        do {
            let page = try await InboxStore.transactions(target, offset: reset ? 0 : (next ?? 0), demo: demo)
            items = reset ? page.items : items + page.items
            count = page.count
            totals = page.totals
            next = page.next
            loadError = nil
        } catch {
            loadError = error.localizedDescription
        }
    }
}
