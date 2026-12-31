import AppKit
import ServiceManagement
import SwiftUI

enum Tint: String, Codable, CaseIterable, Identifiable {
    case blue, purple, pink, red, orange, yellow, green, gray

    var id: String { rawValue }

    var color: Color {
        switch self {
        case .blue: return .blue
        case .purple: return .purple
        case .pink: return .pink
        case .red: return .red
        case .orange: return .orange
        case .yellow: return .yellow
        case .green: return .green
        case .gray: return .gray
        }
    }
}

struct Snippet: Codable, Identifiable, Equatable {
    var id = UUID()
    var title: String
    var text: String
    var tint: Tint
    var hidden: Bool
}

/// Saved items, persisted as JSON in ~/Library/Application Support/Clippy.
final class Store: ObservableObject {
    @Published private(set) var items: [Snippet] = []
    @Published private(set) var errorMessage: String?

    private let fileURL: URL

    init() {
        let base = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask)[0]
        let folder = base.appendingPathComponent("Clippy", isDirectory: true)
        try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        fileURL = folder.appendingPathComponent("snippets.json")
        load()
    }

    private func load() {
        guard FileManager.default.fileExists(atPath: fileURL.path) else { return }
        do {
            items = try JSONDecoder().decode([Snippet].self, from: Data(contentsOf: fileURL))
        } catch {
            // Keep the unreadable file so the next save does not destroy it.
            let backup = fileURL.deletingLastPathComponent()
                .appendingPathComponent("snippets-damaged-\(Int(Date().timeIntervalSince1970)).json")
            try? FileManager.default.moveItem(at: fileURL, to: backup)
            errorMessage = "Could not read your items. A backup was kept as \(backup.lastPathComponent)."
        }
    }

    private func persist() {
        do {
            try JSONEncoder().encode(items).write(to: fileURL, options: .atomic)
            try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: fileURL.path)
            errorMessage = nil
        } catch {
            errorMessage = "Could not save: \(error.localizedDescription)"
        }
    }

    /// Adds a new item at the top, or replaces the one with the same id.
    func save(_ item: Snippet) {
        if let index = items.firstIndex(where: { $0.id == item.id }) {
            items[index] = item
        } else {
            items.insert(item, at: 0)
        }
        persist()
    }

    func delete(_ item: Snippet) {
        items.removeAll { $0.id == item.id }
        persist()
    }

    func move(_ item: Snippet, by offset: Int) {
        guard let from = items.firstIndex(where: { $0.id == item.id }) else { return }
        let to = min(max(from + offset, 0), items.count - 1)
        guard from != to else { return }
        items.insert(items.remove(at: from), at: to)
        persist()
    }

    func copy(_ item: Snippet) {
        let pasteboard = NSPasteboard.general
        pasteboard.clearContents()
        pasteboard.setString(item.text, forType: .string)
        if item.hidden {
            // Asks clipboard managers not to record private items.
            pasteboard.setString("", forType: NSPasteboard.PasteboardType("org.nspasteboard.ConcealedType"))
        }
    }
}

final class AppSettings: ObservableObject {
    private let defaults = UserDefaults.standard

    var onShortcutChange: (() -> Void)?

    @Published var accent: Tint {
        didSet { defaults.set(accent.rawValue, forKey: "accent") }
    }
    @Published var closeAfterCopy: Bool {
        didSet { defaults.set(closeAfterCopy, forKey: "closeAfterCopy") }
    }
    @Published var showPreview: Bool {
        didSet { defaults.set(showPreview, forKey: "showPreview") }
    }
    @Published var globalShortcut: Bool {
        didSet {
            defaults.set(globalShortcut, forKey: "globalShortcut")
            onShortcutChange?()
        }
    }
    @Published private(set) var launchAtLogin = SMAppService.mainApp.status == .enabled
    @Published private(set) var loginError: String?

    init() {
        defaults.register(defaults: ["closeAfterCopy": true, "showPreview": true, "globalShortcut": true])
        accent = Tint(rawValue: defaults.string(forKey: "accent") ?? "") ?? .purple
        closeAfterCopy = defaults.bool(forKey: "closeAfterCopy")
        showPreview = defaults.bool(forKey: "showPreview")
        globalShortcut = defaults.bool(forKey: "globalShortcut")
    }

    func setLaunchAtLogin(_ enabled: Bool) {
        do {
            if enabled {
                try SMAppService.mainApp.register()
            } else {
                try SMAppService.mainApp.unregister()
            }
            loginError = nil
        } catch {
            loginError = error.localizedDescription
        }
        launchAtLogin = SMAppService.mainApp.status == .enabled
    }
}
