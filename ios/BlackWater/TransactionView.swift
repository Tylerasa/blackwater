//  TransactionView.swift
//
//  One transaction, opened from the dashboard's Recent list: what happened
//  and to whom, then its details and the original SMS. Reads
//  GET /api/transactions/{id} from `ledger serve`; the web dashboard shows
//  the same view.

import SwiftUI

struct TransactionView: View {
    let id: Int64
    let demo: Bool
    /// "xmark" when shown as a sheet, "arrow.left" when pushed from a list.
    var closeIcon = "xmark"

    @Environment(\.dismiss) private var dismiss
    @State private var detail: TransactionDetail?
    @State private var loadError: String?
    @State private var tab = Tab.details
    @State private var saving = false

    enum Tab { case details, message }

    var body: some View {
        ScrollView {
            VStack(spacing: 0) {
                top
                content
            }
        }
        .background(Palette.sheet.ignoresSafeArea())
        .environment(\.colorScheme, .light)
        .task {
            do {
                detail = try await InboxStore.transaction(id: id, demo: demo)
            } catch {
                loadError = error.localizedDescription
            }
        }
    }

    private var isIn: Bool { detail?.direction == "credit" }
    private var isFee: Bool { detail?.direction == "fee" }
    private var isTransfer: Bool { detail?.transfer == true }

    // MARK: Top

    private var top: some View {
        VStack(spacing: 0) {
            HStack {
                Button { dismiss() } label: {
                    Image(systemName: closeIcon)
                        .font(.system(size: 17, weight: .semibold))
                        .foregroundStyle(Palette.ink)
                        .frame(width: 44, height: 44)
                        .background(Circle().fill(.white))
                        .shadow(color: Palette.panel.opacity(0.18), radius: 9, y: 4)
                }
                .accessibilityLabel(closeIcon == "xmark" ? "Close" : "Back")
                Spacer()
            }
            .padding(.bottom, 18)

            if let d = detail {
                Image(systemName: isTransfer ? "arrow.left.arrow.right" : isFee ? "percent" : isIn ? "arrow.down" : "arrow.up")
                    .font(.system(size: 28, weight: .semibold))
                    .foregroundStyle(Palette.ink)
                    .frame(width: 76, height: 76)
                    .background(Circle().fill(.white))
                    .overlay(Circle().strokeBorder(Palette.ring, lineWidth: 1.5))
                    .padding(.bottom, 12)
                    .accessibilityHidden(true)
                Text(isTransfer ? "Moved between your accounts" : isFee ? "Charge" : isIn ? "Received" : d.direction == "balance" ? "Balance update" : "Sent")
                    .font(.system(size: 16))
                    .foregroundStyle(Palette.inkMuted)
                    .padding(.bottom, 4)
                Text(Money.string(d.amount) + " " + d.currency)
                    .font(.system(size: 34, weight: .bold))
                    .tracking(-0.6)
                    .foregroundStyle(isIn && !isTransfer ? Palette.moneyIn : Palette.ink)
                    .minimumScaleFactor(0.6)
                    .lineLimit(1)
                Text(d.counterparty.isEmpty ? (isFee ? "Fee" : isIn ? "Money received" : "Payment") : d.counterparty)
                    .font(.system(size: 16))
                    .foregroundStyle(Palette.inkMuted)
                    .multilineTextAlignment(.center)
                    .padding(.top, 4)
                    .padding(.bottom, 14)
                accountChip(d)
            } else if let e = loadError {
                Text(e).font(.system(size: 14)).foregroundStyle(Palette.errorInk).padding(.vertical, 40)
            } else {
                ProgressView().padding(.vertical, 60)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.horizontal, 16)
        .padding(.top, 14)
        .padding(.bottom, 26)
        .background(Palette.card)
    }

    private func accountChip(_ d: TransactionDetail) -> some View {
        let look = AccountLook.of(id: d.accountId, name: d.account)
        return HStack(spacing: 8) {
            Text(look.monogram)
                .font(.system(size: 10, weight: .bold))
                .foregroundStyle(look.text)
                .frame(width: 26, height: 26)
                .background(look.fill, in: Circle())
                .accessibilityHidden(true)
            Text(d.account).font(.system(size: 15, weight: .semibold)).foregroundStyle(Palette.ink)
        }
        .padding(.leading, 6)
        .padding(.trailing, 14)
        .padding(.vertical, 5)
        .overlay(Capsule().strokeBorder(Color(hex: 0xDCDFD5), lineWidth: 1.5))
    }

    // MARK: Tabs

    @ViewBuilder private var content: some View {
        if let d = detail {
            VStack(alignment: .leading, spacing: 0) {
                notice(d)
                tabs.padding(.bottom, 18)
                switch tab {
                case .details: rows(d)
                case .message: message(d)
                }
            }
            .padding(.horizontal, 16)
            .padding(.top, 18)
            .padding(.bottom, 28)
        }
    }

    private var tabs: some View {
        HStack(spacing: 0) {
            tabButton("Details", .details)
            tabButton("Message", .message)
        }
        .padding(4)
        .background(Color(hex: 0xEEF0E8), in: Capsule())
    }

    private func tabButton(_ title: String, _ value: Tab) -> some View {
        let on = tab == value
        return Button { tab = value } label: {
            Text(title)
                .font(.system(size: 15, weight: .semibold))
                .foregroundStyle(on ? Color(hex: 0x173F1E) : Palette.inkMuted)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 10)
                .background(on ? Color.white : Color.clear, in: Capsule())
                .shadow(color: on ? Palette.panel.opacity(0.15) : .clear, radius: 4, y: 2)
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
    }

    private func rows(_ d: TransactionDetail) -> some View {
        var items: [(String, String, Bool)] = [
            ("Date", Dates.instant(d.time).map(Dates.full) ?? "Unknown", false),
            ("Account", d.account, false),
        ]
        if !d.counterparty.isEmpty { items.append((isIn ? "From" : "To", d.counterparty, false)) }
        if isTransfer {
            let other = d.transferWith ?? (isIn ? "An account in your name" : "an account in your name")
            items.append(("Transfer", isIn ? other + " → " + d.account : d.account + " → " + other, false))
        }
        items.append(("Amount", "GHS " + Money.string(d.amount), false))
        if d.fee > 0 { items.append(("Fee", "GHS " + Money.string(d.fee), false)) }
        if d.tax > 0 { items.append(("Tax", "GHS " + Money.string(d.tax), false)) }
        if d.total != d.amount { items.append(("Total", "GHS " + Money.string(d.total), true)) }
        if let b = d.balance { items.append(("Balance after", "GHS " + Money.string(b), false)) }
        if !d.reference.isEmpty { items.append(("Reference", d.reference, false)) }
        for f in d.fields { items.append((f.label, f.value, false)) }
        return VStack(spacing: 0) {
            ForEach(Array(items.enumerated()), id: \.offset) { _, row in
                HStack(alignment: .firstTextBaseline, spacing: 16) {
                    Text(row.0).foregroundStyle(Palette.inkMuted)
                    Spacer(minLength: 8)
                    Text(row.1)
                        .fontWeight(row.2 ? .bold : .semibold)
                        .foregroundStyle(Palette.ink)
                        .multilineTextAlignment(.trailing)
                        .monospacedDigit()
                        .textSelection(.enabled)
                }
                .font(.system(size: 15))
                .padding(.horizontal, 4)
                .padding(.vertical, 13)
                .overlay(alignment: .bottom) { Rectangle().fill(Color(hex: 0xE4E6DC)).frame(height: 1) }
                .accessibilityElement(children: .combine)
            }
        }
    }

    /// Transfer, duplicate and not-counted status, above the tabs.
    @ViewBuilder private func notice(_ d: TransactionDetail) -> some View {
        if d.excluded == true {
            noticeBox(info: true) {
                Text("Not counted in your totals.")
                actionButton("Count it again", excluded: false, primary: false, id: d.id)
            }
        } else if let dup = d.duplicateOf, dup > 0 {
            let when = d.duplicateTime.flatMap(Dates.instant).map(Dates.time) ?? "just before"
            noticeBox(info: false) {
                (Text("Possible duplicate. ").bold()
                    + Text("The same amount was notified from this account at \(when). If it\u{2019}s one payment, don\u{2019}t count this copy."))
                HStack(spacing: 8) {
                    actionButton("Don\u{2019}t count it", excluded: true, primary: true, id: d.id)
                    actionButton("It\u{2019}s separate", excluded: false, primary: false, id: d.id)
                }
            }
        } else if isTransfer {
            noticeBox(info: true) {
                Text("Moved between your own accounts, so it isn\u{2019}t counted as spending or income.")
            }
        }
    }

    private func noticeBox<Content: View>(info: Bool, @ViewBuilder _ content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 10) { content() }
            .font(.system(size: 14))
            .foregroundStyle(info ? Palette.ink : Palette.noticeInk)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 14)
            .padding(.vertical, 12)
            .background(info ? Color(hex: 0xEEF0E8) : Palette.notice, in: RoundedRectangle(cornerRadius: 16))
            .padding(.bottom, 16)
    }

    private func actionButton(_ title: String, excluded: Bool, primary: Bool, id: Int64) -> some View {
        Button {
            Task {
                saving = true
                defer { saving = false }
                if let d = try? await InboxStore.setExcluded(id: id, excluded: excluded) { detail = d }
            }
        } label: {
            Text(title)
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(primary ? .white : Palette.ink)
                .padding(.horizontal, 16)
                .padding(.vertical, 9)
                .background(primary ? Color(hex: 0x173F1E) : .white, in: Capsule())
        }
        .buttonStyle(.plain)
        .disabled(saving || demo)
    }

    @ViewBuilder private func message(_ d: TransactionDetail) -> some View {
        if d.body.isEmpty {
            Text("The original SMS isn\u{2019}t stored for this transaction yet. It\u{2019}s added the next time `ledger serve --messages` reads your Messages history.")
                .font(.system(size: 14))
                .foregroundStyle(Palette.inkMuted)
                .padding(.horizontal, 4)
        } else {
            VStack(alignment: .leading, spacing: 6) {
                Text(d.sender)
                    .font(.system(size: 13))
                    .foregroundStyle(Palette.inkMuted)
                    .padding(.leading, 6)
                Text(d.body)
                    .font(.system(size: 15))
                    .foregroundStyle(Palette.ink)
                    .lineSpacing(3)
                    .textSelection(.enabled)
                    .padding(.horizontal, 15)
                    .padding(.vertical, 12)
                    .background(Color(hex: 0xE9EAE4), in: UnevenRounded())
            }
        }
    }
}

/// A message bubble: rounded, with a small bottom-left corner like Messages.
private struct UnevenRounded: Shape {
    nonisolated func path(in rect: CGRect) -> Path {
        let big: CGFloat = 20, small: CGFloat = 6
        var p = Path()
        p.move(to: CGPoint(x: rect.minX + big, y: rect.minY))
        p.addLine(to: CGPoint(x: rect.maxX - big, y: rect.minY))
        p.addQuadCurve(to: CGPoint(x: rect.maxX, y: rect.minY + big), control: CGPoint(x: rect.maxX, y: rect.minY))
        p.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY - big))
        p.addQuadCurve(to: CGPoint(x: rect.maxX - big, y: rect.maxY), control: CGPoint(x: rect.maxX, y: rect.maxY))
        p.addLine(to: CGPoint(x: rect.minX + small, y: rect.maxY))
        p.addQuadCurve(to: CGPoint(x: rect.minX, y: rect.maxY - small), control: CGPoint(x: rect.minX, y: rect.maxY))
        p.addLine(to: CGPoint(x: rect.minX, y: rect.minY + big))
        p.addQuadCurve(to: CGPoint(x: rect.minX + big, y: rect.minY), control: CGPoint(x: rect.minX, y: rect.minY))
        p.closeSubpath()
        return p
    }
}
