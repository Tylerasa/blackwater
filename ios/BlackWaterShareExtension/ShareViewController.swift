//  ShareViewController.swift
//
//  Appears in the iOS share sheet when you select an SMS in Messages and
//  tap Share…. Presents a sender picker + body editor, then POSTs the
//  message to the Mac's `ledger serve` endpoint over the local network.
//  Nothing here talks to the wider internet.
//
//  IMPORTANT: this file depends on InboxStore.swift being added to BOTH
//  the container app target AND this extension target. In Xcode's File
//  Inspector for InboxStore.swift, check both targets under "Target
//  Membership". Otherwise the extension won't be able to send.
//
//  You must also add both targets to the same App Group in Signing &
//  Capabilities so the extension can read the server URL that the
//  container app saved.

import UIKit
import SwiftUI
import UniformTypeIdentifiers

/// Common Ghanaian MoMo / bank sender IDs. Add yours if it's missing.
/// The last-picked sender is remembered so the next share is one tap.
private let knownSenders: [String] = [
    "MobileMoney",
    "MTN",
    "TelecelCash",
    "Telecel",
    "Ecobank",
    "GCB",
    "Fidelity",
    "Absa",
    "Stanbic",
    "AT",
]

/// Sender-memory key. Lives in the App Group so a re-share picks up your
/// last choice regardless of whether you last touched the container app
/// or the extension.
private let lastSenderKey = "blackwater.lastSender"

private var sharedDefaults: UserDefaults {
    UserDefaults(suiteName: InboxStore.appGroupID) ?? .standard
}

class ShareViewController: UIViewController {

    override func viewDidLoad() {
        super.viewDidLoad()
        extractSharedText { [weak self] text in
            guard let self else { return }
            DispatchQueue.main.async {
                self.presentEditor(prefilledBody: text ?? "")
            }
        }
    }

    // MARK: - Text extraction

    /// Pulls plain text out of the share item, whatever wrapper it came
    /// in. Messages hands us `public.text` when you share a single SMS.
    private func extractSharedText(completion: @escaping (String?) -> Void) {
        guard
            let item = extensionContext?.inputItems.first as? NSExtensionItem,
            let providers = item.attachments
        else {
            completion(nil)
            return
        }
        for provider in providers {
            if provider.hasItemConformingToTypeIdentifier(UTType.text.identifier) {
                provider.loadItem(forTypeIdentifier: UTType.text.identifier, options: nil) { data, _ in
                    if let s = data as? String {
                        completion(s)
                    } else if let d = data as? Data, let s = String(data: d, encoding: .utf8) {
                        completion(s)
                    } else {
                        completion(nil)
                    }
                }
                return
            }
        }
        completion(nil)
    }

    // MARK: - Editor

    private func presentEditor(prefilledBody: String) {
        let lastSender = sharedDefaults.string(forKey: lastSenderKey) ?? knownSenders[0]
        let editor = InboxEditor(
            initialBody: prefilledBody,
            initialSender: lastSender,
            onSave: { [weak self] sender, body in
                self?.persist(sender: sender, body: body)
            },
            onCancel: { [weak self] in
                self?.finish()
            }
        )
        let host = UIHostingController(rootView: editor)
        addChild(host)
        host.view.frame = view.bounds
        host.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(host.view)
        host.didMove(toParent: self)
    }

    private func persist(sender: String, body: String) {
        Task { [weak self] in
            do {
                let resp = try await InboxStore.send(sender: sender, body: body)
                await MainActor.run {
                    sharedDefaults.set(sender, forKey: lastSenderKey)
                    self?.showResultAndFinish(resp)
                }
            } catch {
                await MainActor.run {
                    self?.showError(error)
                }
            }
        }
    }

    private func showResultAndFinish(_ resp: IngestResponse) {
        let title: String
        let msg: String
        switch resp.outcome {
        case "inserted":
            title = "Saved"
            msg = "Recorded as \(resp.direction ?? "transaction")."
        case "duplicate":
            title = "Already saved"
            msg = "This exact message was already in the ledger."
        case "ignored":
            title = "Not a transaction"
            msg = "This looks like a promo, code or notice, so nothing was recorded."
        case "unmatched", "execute_failed", "normalize_failed":
            title = "Queued on your Mac"
            msg = "No template can read this message yet, so it's waiting on your Mac. Run ledger generate --db ~/ledger.db there; the running server adds it within a minute."
        default:
            title = "Unexpected response"
            msg = resp.error ?? resp.outcome
        }
        let alert = UIAlertController(title: title, message: msg, preferredStyle: .alert)
        alert.addAction(UIAlertAction(title: "OK", style: .default) { [weak self] _ in
            self?.finish()
        })
        present(alert, animated: true)
    }

    private func showError(_ error: Error) {
        let alert = UIAlertController(
            title: "Could not send",
            message: error.localizedDescription,
            preferredStyle: .alert
        )
        alert.addAction(UIAlertAction(title: "OK", style: .default) { [weak self] _ in
            self?.finish()
        })
        present(alert, animated: true)
    }

    private func finish() {
        extensionContext?.completeRequest(returningItems: nil)
    }
}

// MARK: - SwiftUI editor

private struct InboxEditor: View {
    let initialBody: String
    let initialSender: String
    let onSave: (_ sender: String, _ body: String) -> Void
    let onCancel: () -> Void

    @State private var sender: String
    // Named `messageBody` (not `body`) because `body: some View` below is
    // SwiftUI's required property — a stored `body` shadows it and the
    // compiler reports "Invalid redeclaration of 'body'".
    @State private var messageBody: String

    init(
        initialBody: String,
        initialSender: String,
        onSave: @escaping (String, String) -> Void,
        onCancel: @escaping () -> Void
    ) {
        self.initialBody = initialBody
        self.initialSender = initialSender
        self.onSave = onSave
        self.onCancel = onCancel
        _sender = State(initialValue: initialSender)
        _messageBody = State(initialValue: initialBody)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section("Sender") {
                    Picker("Sender", selection: $sender) {
                        ForEach(knownSenders, id: \.self) { s in Text(s).tag(s) }
                    }
                    .pickerStyle(.menu)
                    TextField("Or type a custom sender", text: $sender)
                        .autocapitalization(.none)
                        .autocorrectionDisabled(true)
                }
                Section("Message") {
                    TextEditor(text: $messageBody)
                        .frame(minHeight: 140)
                        .autocorrectionDisabled(true)
                }
            }
            .navigationTitle("Send to BlackWater")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel", action: onCancel)
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Send") {
                        onSave(
                            sender.trimmingCharacters(in: .whitespacesAndNewlines),
                            messageBody
                        )
                    }
                    .disabled(messageBody.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
                              sender.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
    }
}
