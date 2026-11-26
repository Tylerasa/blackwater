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
    let days: [Day]
    let month: Totals
    let recent: [Item]
    let count: Int
    let pending: Int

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
        let `in`: Int64
        let out: Int64
        let balance: Int64?
    }

    struct Totals: Codable {
        let from: String
        let `in`: Int64
        let out: Int64
        let fees: Int64
        let count: Int
    }

    struct Item: Codable {
        let time: String
        let direction: String
        let amount: Int64
        let fee: Int64
        let tax: Int64
        let counterparty: String
        let reference: String
        let account: String
    }
}

// MARK: - Fetching

// Lives here rather than in InboxStore.swift because the Share Extension
// compiles InboxStore.swift too, and it has no Summary type.
extension InboxStore {
    /// Fetch the dashboard numbers. `demo` asks the server for made-up
    /// data so the screens can be seen before the ledger has history.
    static func summary(demo: Bool) async throws -> Summary {
        guard !serverURL.isEmpty else {
            throw InboxError.serverURLNotSet
        }
        guard var components = URL(string: serverURL)
            .flatMap({ URLComponents(url: $0.appendingPathComponent("api/summary"), resolvingAgainstBaseURL: false) })
        else {
            throw InboxError.badServerURL(serverURL)
        }
        if demo {
            components.queryItems = [URLQueryItem(name: "demo", value: "1")]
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

    static func time(_ d: Date) -> String {
        d.formatted(.dateTime.day().month(.abbreviated).hour().minute())
    }
}
