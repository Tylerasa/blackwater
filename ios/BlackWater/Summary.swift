//  Summary.swift
//
//  Mirror of Go's report.Summary, the JSON `ledger serve` returns from
//  GET /api/summary. Money is in pesewas (Int64) exactly as the server
//  sends it; formatting happens here so the dashboard and the web page
//  show the same strings.

import Foundation

struct Summary: Codable {
    let generatedAt: String
    let currency: String
    let sample: Bool
    let balance: Int64?
    let change: Change?
    let accounts: [Account]
    let range: String?
    /// What one bar covers: "day", "week" or "month".
    let bucket: String?
    /// The chart's bars, oldest first; each covers `date` through `to`.
    let days: [Day]
    /// Totals for the whole chart range.
    let period: Totals?
    let month: Totals
    let recent: [Item]
    let count: Int
    let pending: Int
    let dbPath: String?

    struct Change: Codable {
        let amount: Int64
        let since: String
    }

    struct Account: Codable, Identifiable {
        let id: String
        let name: String
        let balance: Int64
        let asOf: String
        let count: Int
        let monthChange: Int64
    }

    struct Day: Codable {
        let date: String
        let to: String?
        let `in`: Int64
        let out: Int64
        /// Fees, charges and taxes (also counted in `out`); nil from older servers.
        let fees: Int64?
        let balance: Int64?
    }

    struct Totals: Codable {
        let from: String
        let `in`: Int64
        let out: Int64
        let fees: Int64
        /// Between the owner's own accounts; nil from older servers.
        let moved: Int64?
        let count: Int
    }

    struct Item: Codable {
        /// Row ID for GET /api/transactions/{id}; nil from older servers.
        let id: Int64?
        let time: String
        let direction: String
        let amount: Int64
        let fee: Int64
        let tax: Int64
        let counterparty: String
        let reference: String
        let account: String
        let transfer: Bool?
        let transferWith: String?
        let duplicateOf: Int64?
        let excluded: Bool?
    }
}

// MARK: - Fetching

// Lives here rather than in InboxStore.swift because the Share Extension
// compiles InboxStore.swift too, and it has no Summary type.
extension InboxStore {
    /// Fetch the dashboard numbers for a chart range ("1m", "3m", "1y",
    /// "all"). `demo` asks the server for made-up data so the screens can be
    /// seen before the ledger has history.
    static func summary(range: String, demo: Bool) async throws -> Summary {
        guard !serverURL.isEmpty else {
            throw InboxError.serverURLNotSet
        }
        guard var components = URL(string: serverURL)
            .flatMap({ URLComponents(url: $0.appendingPathComponent("api/summary"), resolvingAgainstBaseURL: false) })
        else {
            throw InboxError.badServerURL(serverURL)
        }
        components.queryItems = [URLQueryItem(name: "range", value: range)]
        if demo {
            components.queryItems?.append(URLQueryItem(name: "demo", value: "1"))
        }
        guard let url = components.url else {
            throw InboxError.badServerURL(serverURL)
        }
        var req = URLRequest(url: url)
        req.timeoutInterval = 8
        if !token.isEmpty {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        let (data, resp) = try await URLSession.shared.data(for: req)
        guard let http = resp as? HTTPURLResponse else {
            throw InboxError.transport("no HTTP response")
        }
        guard http.statusCode == 200 else {
            throw InboxError.server(status: http.statusCode, body: String(data: data, encoding: .utf8) ?? "(no body)")
        }
        do {
            return try JSONDecoder().decode(Summary.self, from: data)
        } catch {
            throw InboxError.transport("decode: \(error.localizedDescription)")
        }
    }
}

/// GET /api/transactions: one page of a group's transactions, newest first.
struct TransactionList: Codable {
    let items: [Summary.Item]
    let count: Int
    let totals: Summary.Totals
    let next: Int?
}

/// Which transactions a list shows: a bar's dates, an account, or the kind
/// behind a pill. Opened from the dashboard.
struct ListTarget: Identifiable, Hashable {
    let id = UUID()
    var title: String
    var from: String?
    var to: String?
    var account: String?
    var kind: String? // "out", "in", "fees", "moved"; nil = all
}

/// GET /api/transactions/{id}: one transaction for the transaction view.
struct TransactionDetail: Codable {
    let id: Int64
    let time: String
    let direction: String
    let amount: Int64
    let fee: Int64
    let tax: Int64
    let total: Int64
    let balance: Int64?
    let currency: String
    let counterparty: String
    let reference: String
    let account: String
    let accountId: String
    let sender: String
    let fields: [Field]
    let body: String
    let transfer: Bool?
    let transferWith: String?
    let duplicateOf: Int64?
    let duplicateTime: String?
    let excluded: Bool?

    struct Field: Codable, Hashable {
        let label: String
        let value: String
    }
}

extension InboxStore {
    static func transaction(id: Int64, demo: Bool) async throws -> TransactionDetail {
        guard !serverURL.isEmpty else { throw InboxError.serverURLNotSet }
        guard var components = URL(string: serverURL)
            .flatMap({ URLComponents(url: $0.appendingPathComponent("api/transactions/\(id)"), resolvingAgainstBaseURL: false) })
        else { throw InboxError.badServerURL(serverURL) }
        if demo { components.queryItems = [URLQueryItem(name: "demo", value: "1")] }
        guard let url = components.url else { throw InboxError.badServerURL(serverURL) }
        var req = URLRequest(url: url)
        req.timeoutInterval = 8
        if !token.isEmpty { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        let (data, resp) = try await URLSession.shared.data(for: req)
        guard let http = resp as? HTTPURLResponse else { throw InboxError.transport("no HTTP response") }
        guard http.statusCode == 200 else {
            throw InboxError.server(status: http.statusCode, body: String(data: data, encoding: .utf8) ?? "(no body)")
        }
        return try JSONDecoder().decode(TransactionDetail.self, from: data)
    }

    static func transactions(_ target: ListTarget, offset: Int, demo: Bool) async throws -> TransactionList {
        guard var components = URL(string: serverURL)
            .flatMap({ URLComponents(url: $0.appendingPathComponent("api/transactions"), resolvingAgainstBaseURL: false) })
        else { throw InboxError.badServerURL(serverURL) }
        var items = [URLQueryItem(name: "offset", value: String(offset)), URLQueryItem(name: "limit", value: "50")]
        for (k, v) in [("from", target.from), ("to", target.to), ("account", target.account), ("kind", target.kind)] {
            if let v, !v.isEmpty { items.append(URLQueryItem(name: k, value: v)) }
        }
        if demo { items.append(URLQueryItem(name: "demo", value: "1")) }
        components.queryItems = items
        guard let url = components.url else { throw InboxError.badServerURL(serverURL) }
        var req = URLRequest(url: url)
        req.timeoutInterval = 8
        if !token.isEmpty { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        let (data, resp) = try await URLSession.shared.data(for: req)
        guard let http = resp as? HTTPURLResponse, http.statusCode == 200 else {
            throw InboxError.server(status: (resp as? HTTPURLResponse)?.statusCode ?? 0, body: String(data: data, encoding: .utf8) ?? "")
        }
        return try JSONDecoder().decode(TransactionList.self, from: data)
    }

    /// Count or don't count a transaction; returns it as stored.
    static func setExcluded(id: Int64, excluded: Bool) async throws -> TransactionDetail {
        guard let url = URL(string: serverURL)?.appendingPathComponent("api/transactions/\(id)") else {
            throw InboxError.badServerURL(serverURL)
        }
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.timeoutInterval = 8
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        if !token.isEmpty { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        req.httpBody = try JSONEncoder().encode(["excluded": excluded])
        let (data, resp) = try await URLSession.shared.data(for: req)
        guard let http = resp as? HTTPURLResponse, http.statusCode == 200 else {
            throw InboxError.server(status: (resp as? HTTPURLResponse)?.statusCode ?? 0, body: String(data: data, encoding: .utf8) ?? "")
        }
        return try JSONDecoder().decode(TransactionDetail.self, from: data)
    }
}

// MARK: - Formatting

enum Money {
    private static let formatter: NumberFormatter = {
        let f = NumberFormatter()
        f.numberStyle = .decimal
        f.minimumFractionDigits = 2
        f.maximumFractionDigits = 2
        f.locale = Locale(identifier: "en_GH")
        return f
    }()

    /// 1234567 pesewas -> "12,345.67"
    static func string(_ pesewas: Int64) -> String {
        formatter.string(from: NSNumber(value: Double(pesewas) / 100)) ?? "0.00"
    }

    /// -5038 -> "−GHS 50.38"; uses a real minus sign like the web page.
    static func signed(_ pesewas: Int64) -> String {
        let sign = pesewas > 0 ? "+" : pesewas < 0 ? "−" : ""
        return sign + "GHS " + string(abs(pesewas))
    }
}

enum Dates {
    private static let dayParser: DateFormatter = {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyy-MM-dd"
        return f
    }()
    private static let iso = ISO8601DateFormatter()

    /// "2026-11-26" (a day in the server's zone) -> Date at local noon.
    static func day(_ s: String) -> Date? {
        dayParser.date(from: s).map { $0.addingTimeInterval(12 * 3600) }
    }

    static func instant(_ s: String) -> Date? { iso.date(from: s) }

    static func short(_ d: Date) -> String {
        d.formatted(.dateTime.day().month(.abbreviated))
    }

    static func long(_ d: Date) -> String {
        d.formatted(.dateTime.day().month(.abbreviated).year())
    }

    static func monthName(_ d: Date) -> String {
        d.formatted(.dateTime.month(.abbreviated))
    }

    static func monthYear(_ d: Date, long: Bool = false) -> String {
        d.formatted(.dateTime.month(long ? .wide : .abbreviated).year())
    }

    /// What one bar covers: "8 Nov", "20–26 Nov", "Nov 2025" (long: with
    /// the year, or the full month name).
    static func bar(_ day: Summary.Day, bucket: String?, long: Bool = false) -> String {
        guard let from = Dates.day(day.date) else { return day.date }
        let to = day.to.flatMap(Dates.day) ?? from
        switch bucket {
        case "month":
            return monthYear(from, long: long)
        case "week":
            let cal = Calendar.current
            let start = cal.component(.month, from: from) == cal.component(.month, from: to)
                ? "\(cal.component(.day, from: from))"
                : short(from)
            return start + "–" + (long ? Dates.long(to) : short(to))
        default:
            return long ? Dates.long(from) : short(from)
        }
    }

    /// "Saturday, 28 November 2026 at 13:19"
    static func full(_ d: Date) -> String {
        d.formatted(.dateTime.weekday(.wide).day().month(.wide).year().hour().minute())
    }

    static func time(_ d: Date) -> String {
        d.formatted(.dateTime.day().month(.abbreviated).hour().minute())
    }
}
