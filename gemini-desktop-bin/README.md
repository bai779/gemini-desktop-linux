# Gemini desktop for Arch Linux

This package runs Google Gemini (`1.24.6`, teamfood) on `x86_64`.
It uses the system `electron44` runtime, a Rust N-API native module (`gemini_native.node`), and a native Go local connector (`gemini-connector`).

Build and install:

```sh
makepkg -si
```

Start `gemini-desktop` or select Gemini from the application menu.
Gemini requires internet access and a Google account.

- Show or hide the window with `Alt+G` (configurable in Settings).
- Close the window to hide Gemini in the tray. Use the tray menu to quit.
- Change shortcuts, Mini Chat, and automatic startup in Settings.
- Local Tasks and Connected Folders require authorization in Settings -> Tasks (`Authorize Tasks`, or `GEMINI_ACCESS_TOKEN`), and use `bubblewrap` (`bwrap`) when installed for sandboxed command execution.
- Use your AUR helper for updates.

Wayland shortcuts require a desktop with the GlobalShortcuts portal.
Window information and text input on Wayland require AT-SPI support in the target application.
X11 text input replaces the clipboard contents.

Enable the experimental Speak to Window feature:

```sh
GEMINI_ENABLE_SPEAK_TO_WINDOW=true gemini-desktop
```

Also set `GEMINI_ENABLE_STW_DESKTOP_CONTEXT=true` to enable desktop context.

Gemini stores settings in `${XDG_CONFIG_HOME:-~/.config}/Gemini/`, Linux connector OAuth state in `${XDG_CONFIG_HOME:-~/.config}/gemini-desktop/`, and logs/sockets in `${XDG_STATE_HOME:-~/.local/state}/gemini-desktop/` and `$XDG_RUNTIME_DIR`.
Add Electron arguments to `${XDG_CONFIG_HOME:-~/.config}/gemini-desktop-flags.conf`, one argument per line.
Lines that start with `#` are comments.

Google's application is proprietary. The Linux integration and connector files use the MIT license.
