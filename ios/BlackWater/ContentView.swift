//  ContentView.swift
//
//  Mac server settings, opened from the dashboard's menu. Two
//  responsibilities:
//    1. Configure the Mac's ledger server URL + optional bearer token.
//    2. Confirm reachability with a Test button that pings /health.
//
//  The actual save-a-message flow lives in the Share Extension.

import SwiftUI

struct ContentView: View {
    @State private var serverURL: String = InboxStore.serverURL
    @State private var token: String = InboxStore.token
    @State private var health: HealthResponse?
    @State private var healthState: HealthState = .unknown
    @State private var testing = false
    @Environment(\.dismiss) private var dismiss

    enum HealthState { case unknown, ok, unreachable }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Text("BlackWater").font(.title2).bold()
                    Text("MoMo / bank SMS → your Mac ledger, over Wi-Fi.")
                        .foregroundStyle(.secondary)
                }

                Section("Mac server") {
                    TextField("http://<hostname>.local:9090", text: $serverURL)
                        .keyboardType(.URL)
                        .autocapitalization(.none)
                        .autocorrectionDisabled(true)
                        .onSubmit(save)

                    SecureField("Bearer token (optional)", text: $token)
                        .autocapitalization(.none)
                        .onSubmit(save)

                    Button {
                        save()
                        Task { await test() }
                    } label: {
                        if testing {
                            HStack { ProgressView(); Text("Testing…") }
                        } else {
                            Text("Save & Test")
                        }
                    }
                    .disabled(testing || serverURL.isEmpty)
                }

                Section("Status") {
                    HStack {
                        Circle()
                            .fill(color(for: healthState))
                            .frame(width: 10, height: 10)
                        Text(label(for: healthState))
                            .foregroundStyle(.primary)
                    }
                    if let h = health {
                        LabeledContent("Cached specs", value: "\(h.specs)")
                        LabeledContent("Stored transactions", value: "\(h.transactions)")
                    }
                }

                Section("How to save an SMS") {
                    Text("In Messages, long-press a MoMo or bank SMS, tap Select, then Share… and BlackWater. Check the sender and tap Send.")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
            }
            .navigationTitle("BlackWater")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") {
                        save()
                        dismiss()
                    }
                }
            }
        }
        .task { await test() }
    }

    private func save() {
        InboxStore.serverURL = serverURL.trimmingCharacters(in: .whitespacesAndNewlines)
        InboxStore.token = token.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private func test() async {
        testing = true
        defer { testing = false }
        let h = await InboxStore.health()
        health = h
        healthState = (h == nil) ? .unreachable : .ok
    }

    private func color(for s: HealthState) -> Color {
        switch s {
        case .unknown: return .gray
        case .ok: return .green
        case .unreachable: return .red
        }
    }

    private func label(for s: HealthState) -> String {
        switch s {
        case .unknown: return "Not tested"
        case .ok: return "Reachable"
        case .unreachable: return "Unreachable — check server URL and that `ledger serve` is running"
        }
    }
}

#Preview {
    ContentView()
}
