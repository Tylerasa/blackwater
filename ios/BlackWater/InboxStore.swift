//  InboxStore.swift
//
//  Ships one SMS at a time to the Mac's `ledger serve` HTTP endpoint over
//  the local network. Shared by both the container app (for testing the
//  connection) and the Share Extension (for the actual save action).
//
//  Settings live in a shared App Group so the container app's Settings
//  screen and the extension see the same server URL + token without any
//  handoff dance. The App Group ID below MUST match what you configure
//  in Signing & Capabilities → App Groups for BOTH targets.

import Foundation

enum InboxStore {
    /// The App Group ID. Free Apple Developer tier allows App Groups
    /// (unlike iCloud), so both targets can read/write shared settings
    /// here. Change this if your reverse-DNS bundle prefix is different
    /// — must also match Signing & Capabilities → App Groups.
    static let appGroupID = "group.com.tylerasa.blackwater"

    private static let serverURLKey = "blackwater.serverURL"
    private static let tokenKey     = "blackwater.token"

    /// Shared defaults across container app + extension.
    private static var defaults: UserDefaults {
        UserDefaults(suiteName: appGroupID) ?? .standard
    }

    /// The server URL the extension will POST to.
    /// Suggested default when unset: http://<mac hostname>.local:9090
    static var serverURL: String {
        get { defaults.string(forKey: serverURLKey) ?? "" }
        set { defaults.set(newValue, forKey: serverURLKey) }
    }

    /// The access token `ledger serve` printed when it started. Only a
    /// server bound to the Mac alone (--addr 127.0.0.1:…) runs without one.
    static var token: String {
        get { defaults.string(forKey: tokenKey) ?? "" }
        set { defaults.set(newValue, forKey: tokenKey) }
    }

    /// Send one message to the Mac. Throws on any network / server error
    /// so the caller (container test button or Share Extension) can show
    /// something useful.
    static func send(sender: String, body: String) async throws -> IngestResponse {
        guard !serverURL.isEmpty else {
            throw InboxError.serverURLNotSet
        }
        guard let ingest = URL(string: serverURL)?.appendingPathComponent("ingest") else {
            throw InboxError.badServerURL(serverURL)
        }
        var req = URLRequest(url: ingest)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        if !token.isEmpty {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        let payload = IngestRequest(
            sender: sender,
            body: body,
            capturedAt: rfc3339(Date())
        )
        req.httpBody = try JSONEncoder().encode(payload)
        req.timeoutInterval = 8

        let (data, resp) = try await URLSession.shared.data(for: req)
        guard let http = resp as? HTTPURLResponse else {
            throw InboxError.transport("no HTTP response")
        }
        // 200 = inserted/duplicate/ignored/unmatched (all "handled";
        // unmatched is queued on the Mac); 422 = parse or normalize
        // error, also queued and still surfaced structurally. Anything
        // else (500 = DB failure) is a transport / server problem.
        if http.statusCode >= 400 && http.statusCode != 422 {
            let msg = String(data: data, encoding: .utf8) ?? "(no body)"
            throw InboxError.server(status: http.statusCode, body: msg)
        }
        do {
            return try JSONDecoder().decode(IngestResponse.self, from: data)
        } catch {
            throw InboxError.transport("decode: \(error.localizedDescription)")
        }
    }

    /// Ping /health with the token, so the reply also says whether the
    /// token works. Returns nil on failure so UI can render "unreachable".
    static func health() async -> HealthResponse? {
        guard !serverURL.isEmpty else { return nil }
        guard let url = URL(string: serverURL)?.appendingPathComponent("health") else { return nil }
        var req = URLRequest(url: url)
        req.timeoutInterval = 4
        if !token.isEmpty {
            req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        do {
            let (data, resp) = try await URLSession.shared.data(for: req)
            guard let http = resp as? HTTPURLResponse, http.statusCode == 200 else { return nil }
            return try JSONDecoder().decode(HealthResponse.self, from: data)
        } catch {
            return nil
        }
    }

    private static func rfc3339(_ d: Date) -> String {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f.string(from: d)
    }
}

// MARK: - Wire types

struct IngestRequest: Codable {
    let sender: String
    let body: String
    let capturedAt: String
}

/// Mirror of Go's ingestResponse. Fields are optional because a given
/// outcome only sets a subset (e.g. rowId only on inserted).
struct IngestResponse: Codable {
    let outcome: String
    let fingerprint: String?
    let rowId: Int64?
    let direction: String?
    let skeleton: String?
    let error: String?
}

struct HealthResponse: Codable {
    let status: String
    let specs: Int
    let transactions: Int
    /// Whether the server accepts our token. Missing from servers built
    /// before it was added, which can't tell us.
    let authorized: Bool?
}

// MARK: - Errors

enum InboxError: LocalizedError {
    case serverURLNotSet
    case badServerURL(String)
    case transport(String)
    case server(status: Int, body: String)

    var errorDescription: String? {
        switch self {
        case .serverURLNotSet:
            return "Server URL is not set. Open BlackWater on this device and configure it in Settings."
        case .badServerURL(let s):
            return "Server URL is not a valid URL: \(s)"
        case .transport(let m):
            return "Network error: \(m). Is your Mac awake and on the same Wi-Fi? Is `ledger serve` running?"
        case .server(let status, let body):
            return "Server returned \(status): \(body)"
        }
    }
}
