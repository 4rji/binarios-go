import AppKit
import SwiftUI

/// Screen state. It lives outside the views so a half-written item survives closing the popover.
final class UIState: ObservableObject {
    enum Screen { case list, editor, settings }

    @Published var screen = Screen.list
    @Published var search = ""
    @Published var hoveredID: UUID?
    @Published var copiedID: UUID?
    @Published var confirmDeleteID: UUID?
    @Published var draft = Snippet(title: "", text: "", tint: .blue, hidden: false)
    @Published var isNewDraft = true

    func startNew(text: String = "", tint: Tint) {
        draft = Snippet(title: "", text: text, tint: tint, hidden: false)
        isNewDraft = true
        screen = .editor
    }

    func edit(_ item: Snippet) {
        draft = item
        isNewDraft = false
        screen = .editor
    }
}

struct RootView: View {
    @ObservedObject var store: Store
    @ObservedObject var settings: AppSettings
    @ObservedObject var ui: UIState
    let close: () -> Void

    var body: some View {
        VStack(spacing: 0) {
            switch ui.screen {
            case .list: ListScreen(store: store, settings: settings, ui: ui, close: close)
            case .editor: EditorScreen(store: store, ui: ui)
            case .settings: SettingsScreen(settings: settings, ui: ui)
            }
        }
        .frame(width: 340, height: 460)
        .tint(settings.accent.color)
    }
}

struct Header<Actions: View>: View {
    let title: String
    let color: Color
    @ViewBuilder let actions: Actions

    var body: some View {
        HStack(spacing: 12) {
            Text(title).font(.headline)
            Spacer()
            actions
        }
        .buttonStyle(.plain)
        .foregroundStyle(.white)
        .padding(.horizontal, 14)
        .frame(height: 44)
        .background(color.gradient)
    }
}

struct ListScreen: View {
    @ObservedObject var store: Store
    @ObservedObject var settings: AppSettings
    @ObservedObject var ui: UIState
    let close: () -> Void

    private var filtered: [Snippet] {
        guard !ui.search.isEmpty else { return store.items }
        return store.items.filter {
            $0.title.localizedCaseInsensitiveContains(ui.search)
                || (!$0.hidden && $0.text.localizedCaseInsensitiveContains(ui.search))
        }
    }

    var body: some View {
        Header(title: "Clippy", color: settings.accent.color) {
            Button {
                let text = NSPasteboard.general.string(forType: .string) ?? ""
                ui.startNew(text: text, tint: settings.accent)
            } label: { Image(systemName: "doc.on.clipboard") }
                .help("Save what is in the clipboard")
            Button { ui.startNew(tint: settings.accent) } label: { Image(systemName: "plus") }
                .keyboardShortcut("n")
                .help("New item (⌘N)")
            Button { ui.screen = .settings } label: { Image(systemName: "gearshape.fill") }
                .keyboardShortcut(",")
                .help("Settings (⌘,)")
        }

        TextField("Search", text: $ui.search)
            .textFieldStyle(.roundedBorder)
            .padding(10)

        if let error = store.errorMessage {
            Text(error).font(.caption).foregroundStyle(.red).padding(.horizontal, 10)
        }

        if filtered.isEmpty {
            VStack(spacing: 8) {
                Image(systemName: "paperclip").font(.system(size: 34))
                Text(store.items.isEmpty ? "Nothing saved yet" : "No matches")
                if store.items.isEmpty {
                    Text("Press + to add your first item.").font(.caption)
                }
            }
            .foregroundStyle(.secondary)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        } else {
            ScrollView {
                LazyVStack(spacing: 6) {
                    ForEach(filtered) { item in row(item) }
                }
                .padding(.horizontal, 10)
                .padding(.bottom, 10)
            }
        }
    }

    private func row(_ item: Snippet) -> some View {
        let copied = ui.copiedID == item.id
        return HStack(spacing: 10) {
            Button { copy(item) } label: {
                HStack(spacing: 10) {
                    Capsule().fill(item.tint.color).frame(width: 5, height: 32)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(item.title).font(.system(size: 13, weight: .semibold)).lineLimit(1)
                        if item.hidden {
                            Text("••••••••").font(.caption).foregroundStyle(.secondary)
                        } else if settings.showPreview {
                            Text(item.text).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                        }
                    }
                    Spacer(minLength: 0)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("Click to copy")

            if ui.confirmDeleteID == item.id {
                Button("Delete") { store.delete(item); ui.confirmDeleteID = nil }
                    .foregroundStyle(.red)
                Button("Keep") { ui.confirmDeleteID = nil }
            } else if copied {
                Label("Copied!", systemImage: "checkmark.circle.fill")
                    .font(.caption.bold())
                    .foregroundStyle(.green)
            } else if ui.hoveredID == item.id {
                Button { ui.edit(item) } label: { Image(systemName: "pencil").font(.system(size: 17)) }
                    .buttonStyle(.borderless)
                    .help("Edit")
                Button { ui.confirmDeleteID = item.id } label: { Image(systemName: "trash").font(.system(size: 17)) }
                    .buttonStyle(.borderless)
                    .help("Delete")
            }
        }
        .padding(8)
        .frame(minHeight: 48)
        .background(
            RoundedRectangle(cornerRadius: 10)
                .fill(item.tint.color.opacity(ui.hoveredID == item.id || copied ? 0.22 : 0.10))
        )
        .onHover { inside in
            if inside {
                ui.hoveredID = item.id
            } else if ui.hoveredID == item.id {
                ui.hoveredID = nil
            }
        }
        .contextMenu {
            Button("Copy") { copy(item) }
            Button("Edit") { ui.edit(item) }
            Button("Move Up") { store.move(item, by: -1) }
            Button("Move Down") { store.move(item, by: 1) }
            Divider()
            Button("Delete…") { ui.confirmDeleteID = item.id }
        }
    }

    private func copy(_ item: Snippet) {
        store.copy(item)
        ui.copiedID = item.id
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.6) {
            guard ui.copiedID == item.id else { return }
            ui.copiedID = nil
            if settings.closeAfterCopy { close() }
        }
    }
}

struct EditorScreen: View {
    @ObservedObject var store: Store
    @ObservedObject var ui: UIState

    private var isValid: Bool {
        !ui.draft.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        Header(title: ui.isNewDraft ? "New item" : "Edit item", color: ui.draft.tint.color) {
            Button("Cancel") { ui.screen = .list }
                .keyboardShortcut(.cancelAction)
        }

        VStack(alignment: .leading, spacing: 12) {
            TextField("Name (optional)", text: $ui.draft.title)
                .textFieldStyle(.roundedBorder)

            Text("Content to copy").font(.caption).foregroundStyle(.secondary)
            TextEditor(text: $ui.draft.text)
                .font(.system(size: 13, design: .monospaced))
                .scrollContentBackground(.hidden)
                .padding(6)
                .background(RoundedRectangle(cornerRadius: 8).fill(Color.primary.opacity(0.06)))

            TintPicker(selection: $ui.draft.tint)

            Toggle("Hide content in the list", isOn: $ui.draft.hidden)

            Button(action: save) {
                Text("Save").bold().frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .controlSize(.large)
            .tint(ui.draft.tint.color)
            .keyboardShortcut(.return, modifiers: .command)
            .disabled(!isValid)
        }
        .padding(14)
    }

    private func save() {
        var item = ui.draft
        item.title = item.title.trimmingCharacters(in: .whitespacesAndNewlines)
        if item.title.isEmpty {
            if item.hidden {
                item.title = "Private item"
            } else {
                let firstLine = item.text.trimmingCharacters(in: .whitespacesAndNewlines)
                    .components(separatedBy: .newlines).first ?? ""
                item.title = String(firstLine.prefix(40))
            }
        }
        store.save(item)
        ui.search = ""
        ui.screen = .list
    }
}

struct TintPicker: View {
    @Binding var selection: Tint

    var body: some View {
        HStack(spacing: 10) {
            ForEach(Tint.allCases) { tint in
                Button { selection = tint } label: {
                    Circle()
                        .fill(tint.color)
                        .frame(width: 20, height: 20)
                        .overlay(
                            Circle().strokeBorder(Color.primary, lineWidth: selection == tint ? 2 : 0)
                        )
                }
                .buttonStyle(.plain)
                .help(tint.rawValue.capitalized)
            }
        }
    }
}

struct SettingsScreen: View {
    @ObservedObject var settings: AppSettings
    @ObservedObject var ui: UIState

    var body: some View {
        Header(title: "Settings", color: settings.accent.color) {
            Button("Done") { ui.screen = .list }
                .keyboardShortcut(.cancelAction)
        }

        VStack(alignment: .leading, spacing: 14) {
            Toggle("Open at login", isOn: Binding(
                get: { settings.launchAtLogin },
                set: { settings.setLaunchAtLogin($0) }
            ))
            if let error = settings.loginError {
                Text(error).font(.caption).foregroundStyle(.red)
            }
            Toggle("Close window after copying", isOn: $settings.closeAfterCopy)
            Toggle("Show content preview", isOn: $settings.showPreview)
            Toggle("Open with ⇧⌘V from anywhere", isOn: $settings.globalShortcut)

            Divider()

            Text("Theme color")
            TintPicker(selection: $settings.accent)

            Spacer()

            Text("Items are stored on this Mac without encryption. Do not use Clippy as a password manager.")
                .font(.caption)
                .foregroundStyle(.secondary)

            Button("Quit Clippy") { NSApp.terminate(nil) }
                .keyboardShortcut("q")
                .frame(maxWidth: .infinity)
        }
        .toggleStyle(.switch)
        .padding(14)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
    }
}
