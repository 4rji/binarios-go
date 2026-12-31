import AppKit
import Carbon.HIToolbox
import SwiftUI

final class AppDelegate: NSObject, NSApplicationDelegate, NSPopoverDelegate {
    private let store = Store()
    private let settings = AppSettings()
    private let ui = UIState()
    private let popover = NSPopover()
    private var statusItem: NSStatusItem!
    private var hotKey: EventHotKeyRef?

    func applicationDidFinishLaunching(_ notification: Notification) {
        statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
        if let button = statusItem.button {
            button.image = NSImage(systemSymbolName: "paperclip", accessibilityDescription: "Clippy")
            button.target = self
            button.action = #selector(statusClicked)
            button.sendAction(on: [.leftMouseUp, .rightMouseUp])
        }

        let root = RootView(store: store, settings: settings, ui: ui) { [weak self] in
            self?.popover.performClose(nil)
        }
        popover.contentViewController = NSHostingController(rootView: root)
        // Without a size before show(), AppKit positions the popover for an empty view and it overlaps the menu bar.
        popover.contentSize = NSSize(width: 340, height: 460)
        popover.behavior = .transient
        popover.delegate = self

        installEditMenu()
        installHotKeyHandler()
        settings.onShortcutChange = { [weak self] in self?.updateHotKey() }
        updateHotKey()
    }

    @objc private func statusClicked() {
        let event = NSApp.currentEvent
        let secondary = event?.type == .rightMouseUp || event?.modifierFlags.contains(.control) == true
        if secondary {
            showMenu()
        } else {
            togglePopover()
        }
    }

    private func showMenu() {
        popover.performClose(nil)

        let menu = NSMenu()
        let entries: [(String, Selector)] = [
            ("Open Clippy", #selector(openList)),
            ("Settings…", #selector(openSettings)),
            ("Open at Login", #selector(toggleLogin)),
            ("Quit Clippy", #selector(quit)),
        ]
        for (title, action) in entries {
            if action == #selector(quit) { menu.addItem(.separator()) }
            let item = menu.addItem(withTitle: title, action: action, keyEquivalent: "")
            item.target = self
            if action == #selector(toggleLogin) { item.state = settings.launchAtLogin ? .on : .off }
        }

        // Attached only while open, so a left click keeps opening the popover.
        statusItem.menu = menu
        statusItem.button?.performClick(nil)
        statusItem.menu = nil
    }

    @objc private func openList() { show(.list) }

    @objc private func openSettings() { show(.settings) }

    @objc private func toggleLogin() {
        settings.setLaunchAtLogin(!settings.launchAtLogin)
        if settings.loginError != nil { show(.settings) }
    }

    @objc private func quit() { NSApp.terminate(nil) }

    private func show(_ screen: UIState.Screen) {
        ui.screen = screen
        // Wait for the menu to finish closing before opening the popover.
        DispatchQueue.main.async {
            if !self.popover.isShown { self.togglePopover() }
        }
    }

    /// Settings is not kept across closes; a half-written item in the editor is.
    func popoverDidClose(_ notification: Notification) {
        if ui.screen == .settings { ui.screen = .list }
    }

    func togglePopover() {
        guard let button = statusItem.button else { return }
        if popover.isShown {
            popover.performClose(nil)
        } else {
            ui.hoveredID = nil
            ui.confirmDeleteID = nil
            NSApp.activate(ignoringOtherApps: true)
            popover.show(relativeTo: button.bounds, of: button, preferredEdge: .minY)
            popover.contentViewController?.view.window?.makeKey()
        }
    }

    /// A menu bar app has no visible menu, but ⌘C, ⌘V, etc. only work in text fields if one exists.
    private func installEditMenu() {
        let edit = NSMenu(title: "Edit")
        edit.addItem(withTitle: "Undo", action: Selector(("undo:")), keyEquivalent: "z")
        edit.addItem(withTitle: "Redo", action: Selector(("redo:")), keyEquivalent: "Z")
        edit.addItem(withTitle: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "x")
        edit.addItem(withTitle: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        edit.addItem(withTitle: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        edit.addItem(withTitle: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")

        let editItem = NSMenuItem()
        editItem.submenu = edit
        let mainMenu = NSMenu()
        mainMenu.addItem(editItem)
        NSApp.mainMenu = mainMenu
    }

    private func installHotKeyHandler() {
        var event = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
        InstallEventHandler(GetApplicationEventTarget(), { _, _, userData in
            guard let userData = userData else { return noErr }
            let delegate = Unmanaged<AppDelegate>.fromOpaque(userData).takeUnretainedValue()
            DispatchQueue.main.async { delegate.togglePopover() }
            return noErr
        }, 1, &event, Unmanaged.passUnretained(self).toOpaque(), nil)
    }

    private func updateHotKey() {
        if let current = hotKey {
            UnregisterEventHotKey(current)
            hotKey = nil
        }
        guard settings.globalShortcut else { return }
        let id = EventHotKeyID(signature: OSType(0x434C_5059), id: 1) // "CLPY"
        RegisterEventHotKey(UInt32(kVK_ANSI_V), UInt32(cmdKey | optionKey), id,
                            GetApplicationEventTarget(), 0, &hotKey)
    }
}

let app = NSApplication.shared
let delegate = AppDelegate()
app.delegate = delegate
app.setActivationPolicy(.accessory)
app.run()
