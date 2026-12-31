# Clippy

A tiny macOS menu bar app to save text and copy it back with one click.
Requires macOS 13 or newer. No dependencies.

## Install

```sh
xcode-select --install        # only once, if you do not have the Apple tools
sh build.sh
cp -R build/Clippy.app /Applications/
open /Applications/Clippy.app
```

A paperclip icon appears next to the clock.

## Use

| Action | How |
| --- | --- |
| Open / close | Click the paperclip, or ⇧⌘V |
| Menu (Settings, Open at Login, Quit) | Right-click the paperclip |
| Copy an item | Click it |
| New item | `+` or ⌘N |
| Save the current clipboard | Clipboard button |
| Edit / delete / reorder | Hover or right-click an item |
| Settings | Gear or ⌘, |

## Data

Items are saved in `~/Library/Application Support/Clippy/snippets.json`, readable only by your
user but **not encrypted**. "Hide content" only hides it on screen. Do not store passwords.
