package cua

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// MaxClipboardBytes matches upstream 1.30.5 64 KiB clipboard limit.
const MaxClipboardBytes = 64 * 1024

var (
	blockedPasswordManagers = []string{
		"1password", "bitwarden", "keepass", "keepassxc", "dashlane",
		"lastpass", "keeper", "keeperpasswordmanager", "protonpass",
		"proton pass", "enpass", "roboform", "seahorse", "kwalletmanager",
	}

	blockedAuthDialogs = []string{
		"polkit-gnome-authentication-agent", "polkit-kde-authentication-agent",
		"xfce-polkit", "lxpolkit", "mate-polkit", "polkit-mate-authentication-agent",
		"pinentry", "gcr-prompter", "gksu", "kdesu", "kdesudo", "ssh-askpass",
		"x11-ssh-askpass", "lxqt-openssh-askpass",
	}

	blockedLockers = []string{
		"xscreensaver", "i3lock", "swaylock", "gtklock", "light-locker",
		"xfce4-screensaver", "kscreenlocker", "kscreenlocker_greet",
		"gnome-screensaver",
	}

	blockedPanels = []string{
		"xfce4-panel", "polybar", "waybar", "tint2", "plank",
		"plasmashell", "mate-panel", "lxpanel", "lxqt-panel",
		"cairo-dock", "latte-dock", "xfce4-appfinder",
		"rofi", "wofi", "dmenu", "ulauncher", "albert",
		"gnome-shell", // shell overlay/lock screen check is only matched by class/exe below when exact
	}

	blockedTerminals = []string{
		"gnome-terminal", "gnome-terminal-server", "konsole", "xfce4-terminal",
		"alacritty", "kitty", "wezterm", "wezterm-gui", "foot", "xterm",
		"urxvt", "rxvt", "rxvt-unicode", "terminator", "tilix", "qterminal",
		"lxterminal", "mate-terminal", "st", "ghostty", "rio", "warp-terminal",
		"cool-retro-term", "sakura", "terminology", "guake", "yakuake", "tilda",
	}

	blockedTitleMarkers = []string{
		"devtools -",
		"developer tools -",
		"developer tools —",
		"1password",
		"bitwarden",
		"keepass",
		"dashlane",
		"lastpass",
		"keeper password",
		"proton pass",
		"enpass",
		"roboform",
		"authentication required",
		"unlock keyring",
		"unlock login keyring",
		"sudo password",
		"enter password",
		"pinentry",
	}

	blockedLaunchBinaries = map[string]string{
		"sudo":        "privilege escalation tool",
		"su":          "privilege escalation tool",
		"pkexec":      "privilege escalation tool",
		"doas":        "privilege escalation tool",
		"gksudo":      "privilege escalation tool",
		"gksu":        "privilege escalation tool",
		"kdesu":       "privilege escalation tool",
		"kdesudo":     "privilege escalation tool",
		"sh":          "shell",
		"bash":        "shell",
		"zsh":         "shell",
		"fish":        "shell",
		"dash":        "shell",
		"ksh":         "shell",
		"csh":         "shell",
		"tcsh":        "shell",
		"python":      "script interpreter",
		"python3":     "script interpreter",
		"perl":        "script interpreter",
		"ruby":        "script interpreter",
		"node":        "script interpreter",
		"pwsh":        "shell",
		"powershell":  "shell",
		"cmd":         "shell",
		"apt":         "package manager",
		"apt-get":     "package manager",
		"dpkg":        "package manager",
		"pacman":      "package manager",
		"paru":        "package manager",
		"yay":         "package manager",
		"dnf":         "package manager",
		"yum":         "package manager",
		"rpm":         "package manager",
		"zypper":      "package manager",
		"flatpak":     "package manager",
		"snap":        "package manager",
		"systemctl":   "system administration tool",
		"visudo":      "system administration tool",
		"passwd":      "system administration tool",
		"chpasswd":    "system administration tool",
		"usermod":     "system administration tool",
		"useradd":     "system administration tool",
		"userdel":     "system administration tool",
		"mount":       "system administration tool",
		"umount":      "system administration tool",
		"fdisk":       "system administration tool",
		"parted":      "system administration tool",
		"mkfs":        "system administration tool",
		"iptables":    "system administration tool",
		"nft":         "system administration tool",
		"ufw":         "system administration tool",
		"crontab":     "system administration tool",
		"ssh":         "remote access tool",
		"scp":         "remote access tool",
		"gpg":         "cryptography tool",
		"gnome-disks": "disk administration tool",
		"gparted":     "disk administration tool",
	}

	blockedURISchemes = []string{
		"file:",
		"about:",
		"javascript:",
		"data:",
		"chrome:",
		"chrome-untrusted:",
		"edge:",
		"chrome-extension:",
		"moz-extension:",
		"devtools:",
		"view-source:",
		"shell:",
		"ms-settings:",
	}
)

func allowTerminals() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GEMINI_CUA_ALLOW_TERMINALS"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// CheckNotRoot refuses CUA execution when running as UID 0.
func CheckNotRoot() error {
	if os.Geteuid() == 0 {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: "computer control is disabled while running as root; restart as a standard user",
		}
	}
	return nil
}

func describeWindow(win WindowInfo) string {
	var parts []string
	if t := strings.TrimSpace(win.Title); t != "" {
		parts = append(parts, fmt.Sprintf("title=%q", t))
	}
	if a := strings.TrimSpace(win.AppName); a != "" {
		parts = append(parts, fmt.Sprintf("app=%q", a))
	}
	if c := strings.TrimSpace(win.Class); c != "" && !strings.EqualFold(c, win.AppName) {
		parts = append(parts, fmt.Sprintf("class=%q", c))
	}
	if win.PID > 0 {
		parts = append(parts, fmt.Sprintf("pid=%d", win.PID))
	}
	if len(parts) == 0 {
		return "unknown window"
	}
	return strings.Join(parts, ", ")
}

func isOwnDesktopWindow(win WindowInfo, selfPIDs map[int]bool) bool {
	if win.PID > 0 && selfPIDs[win.PID] {
		return true
	}
	if win.PID == 0 {
		appLower := strings.ToLower(strings.TrimSpace(win.AppName))
		classLower := strings.ToLower(strings.TrimSpace(win.Class))
		for _, field := range []string{appLower, classLower} {
			if field == "com.google.gemini" || field == "gemini-desktop" {
				return true
			}
		}
	}
	return false
}

// CheckWindowAllowed validates whether win may receive pointer or keyboard input.
func CheckWindowAllowed(win WindowInfo, selfPIDs map[int]bool) error {
	if isOwnDesktopWindow(win, selfPIDs) {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: fmt.Sprintf("refusing to actuate own process window (%s); focus a target window first using open_app or click", describeWindow(win)),
		}
	}

	exeBase := strings.ToLower(filepath.Base(strings.TrimSpace(win.ExePath)))
	appLower := strings.ToLower(strings.TrimSpace(win.AppName))
	classLower := strings.ToLower(strings.TrimSpace(win.Class))
	titleLower := strings.ToLower(strings.TrimSpace(win.Title))

	checkList := func(list []string, reason string, allowSubstring bool, suffix string) error {
		for _, item := range list {
			if item == "gnome-shell" {
				// Only block gnome-shell overlay/panel if both exe and class match shell chrome directly.
				if exeBase == item && (classLower == "" || classLower == item) {
					return &PolicyError{
						Code:    ErrCodeSecurityBlocked,
						Message: fmt.Sprintf("blocked %s %q%s", reason, item, suffix),
					}
				}
				continue
			}
			for _, field := range []string{exeBase, appLower, classLower} {
				if field == "" {
					continue
				}
				if field == item || (allowSubstring && len(item) >= 5 && strings.Contains(field, item)) {
					return &PolicyError{
						Code:    ErrCodeSecurityBlocked,
						Message: fmt.Sprintf("blocked %s %q%s", reason, field, suffix),
					}
				}
			}
		}
		return nil
	}

	if err := checkList(blockedPasswordManagers, "password manager", true, ""); err != nil {
		return err
	}
	if err := checkList(blockedAuthDialogs, "security prompt", true, ""); err != nil {
		return err
	}
	if err := checkList(blockedLockers, "lock screen surface", false, ""); err != nil {
		return err
	}
	if win.IsDock {
		label := strings.TrimSpace(win.AppName)
		if label == "" {
			label = strings.TrimSpace(win.Class)
		}
		if label == "" {
			label = "dock"
		}
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: fmt.Sprintf("blocked desktop panel %q; use open_app with the app name or window title to switch or focus existing windows", label),
		}
	}
	if err := checkList(blockedPanels, "desktop panel", false, "; use open_app with the app name or window title to switch or focus existing windows"); err != nil {
		return err
	}
	if !allowTerminals() {
		if err := checkList(blockedTerminals, "terminal emulator", false, ""); err != nil {
			return err
		}
	}

	// Special exact checks for short-named terminals/tools like "st" or "xfce4-terminal"
	if strings.Contains(classLower, "devtools") {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: fmt.Sprintf("blocked window class %q (devtools)", win.Class),
		}
	}
	if strings.TrimSpace(titleLower) == "authenticate" {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: "blocked protected window matching \"authenticate\"",
		}
	}
	for _, marker := range blockedTitleMarkers {
		if strings.Contains(titleLower, marker) {
			return &PolicyError{
				Code:    ErrCodeSecurityBlocked,
				Message: fmt.Sprintf("blocked protected window matching %q", marker),
			}
		}
	}
	return nil
}

// CheckHotkeyAllowed rejects dangerous system, VT-switch, and window-switching shortcuts.
func CheckHotkeyAllowed(keys []KeySpec) error {
	var hasCtrl, hasAlt, hasShift, hasMeta, hasDel, hasTab, hasEsc, hasBackspace bool
	var vtKey string
	for _, k := range keys {
		switch k.Canonical {
		case "ctrl", "control_r":
			hasCtrl = true
		case "alt", "alt_r":
			hasAlt = true
		case "shift", "shift_r":
			hasShift = true
		case "meta", "super_r":
			hasMeta = true
		case "delete":
			hasDel = true
		case "tab":
			hasTab = true
		case "escape":
			hasEsc = true
		case "backspace":
			hasBackspace = true
		case "f1", "f2", "f3", "f4", "f5", "f6", "f7", "f8", "f9", "f10", "f11", "f12":
			vtKey = k.Canonical
		}
	}

	if hasMeta {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: "desktop shell shortcuts (Super/Meta+key) are blocked",
		}
	}
	if hasCtrl && hasAlt && hasDel {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: "system shortcut (Ctrl+Alt+Del) is blocked",
		}
	}
	if hasCtrl && hasAlt && hasBackspace {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: "system shortcut (Ctrl+Alt+Backspace) is blocked",
		}
	}
	if hasCtrl && hasAlt && vtKey != "" {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: fmt.Sprintf("VT-switch shortcut (Ctrl+Alt+%s) is blocked", strings.ToUpper(vtKey)),
		}
	}
	if hasAlt && hasTab {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: "window-switching shortcut (Alt+Tab) is blocked",
		}
	}
	if hasAlt && hasEsc {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: "window-cycling shortcut (Alt+Esc) is blocked",
		}
	}
	if hasCtrl && hasShift && hasEsc {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: "system shortcut (Ctrl+Shift+Esc) is blocked",
		}
	}
	if hasCtrl && hasEsc {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: "system shortcut (Ctrl+Esc) is blocked",
		}
	}
	return nil
}

// CheckTypedTextAllowed rejects control characters (other than \n and \t) and dangerous URI schemes.
func CheckTypedTextAllowed(text string) error {
	for _, r := range text {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return &PolicyError{
				Code:    ErrCodeSecurityBlocked,
				Message: "typing control characters is blocked by safety policy",
			}
		}
	}
	normalized := strings.ReplaceAll(strings.ToLower(text), `\`, "/")
	for _, scheme := range blockedURISchemes {
		if containsSchemeSkippingIgnorable(normalized, scheme) {
			return &PolicyError{
				Code:    ErrCodeSecurityBlocked,
				Message: fmt.Sprintf("typing internal or script URI %q is blocked by safety policy", scheme),
			}
		}
	}
	return nil
}

func isIgnorableURIRune(r rune) bool {
	return r <= 0x20 || r == 0x7f || r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff'
}

func containsSchemeSkippingIgnorable(s, scheme string) bool {
	runes := []rune(s)
	schemeRunes := []rune(scheme)
	for i := range runes {
		if isIgnorableURIRune(runes[i]) {
			continue
		}
		// Only match scheme at string start or after a delimiter that can start a URL token.
		if i > 0 {
			prev := runes[i-1]
			if (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') || prev == '-' || prev == '+' || prev == '.' {
				continue
			}
		}
		if matchPrefixSkippingIgnorable(runes[i:], schemeRunes) {
			return true
		}
	}
	return false
}

func matchPrefixSkippingIgnorable(haystack, needle []rune) bool {
	j := 0
	for _, r := range haystack {
		if isIgnorableURIRune(r) {
			continue
		}
		if r != needle[j] {
			return false
		}
		j++
		if j == len(needle) {
			return true
		}
	}
	return false
}

func checkBlockedAppCandidates(trimmed string) error {
	normSlash := strings.ReplaceAll(trimmed, `\`, "/")
	lower := strings.ToLower(trimmed)
	base := strings.ToLower(filepath.Base(normSlash))
	for _, candidate := range []string{lower, base} {
		if reason, blocked := blockedLaunchBinaries[candidate]; blocked {
			return &PolicyError{
				Code:    ErrCodeSecurityBlocked,
				Message: fmt.Sprintf("computer control is blocked for %q (%s)", trimmed, reason),
			}
		}
		for _, pm := range blockedPasswordManagers {
			if candidate == pm || (len(pm) >= 5 && strings.Contains(candidate, pm)) {
				return &PolicyError{
					Code:    ErrCodeSecurityBlocked,
					Message: fmt.Sprintf("computer control is blocked for %q (password manager)", trimmed),
				}
			}
		}
		for _, ad := range blockedAuthDialogs {
			if candidate == ad || strings.Contains(candidate, ad) {
				return &PolicyError{
					Code:    ErrCodeSecurityBlocked,
					Message: fmt.Sprintf("computer control is blocked for %q (security prompt)", trimmed),
				}
			}
		}
		if !allowTerminals() {
			for _, term := range blockedTerminals {
				if candidate == term {
					return &PolicyError{
						Code:    ErrCodeSecurityBlocked,
						Message: fmt.Sprintf("computer control is blocked for %q (terminal emulator)", trimmed),
					}
				}
			}
		}
	}
	return nil
}

// CheckWindowQueryAllowed validates an open_app target used for existing-window title matching.
// Normal window title punctuation (?, |, *, :, quotes, dashes) is permitted here; strict
// CheckAppNameAllowed is still enforced before spawning any new process.
func CheckWindowQueryAllowed(raw string) error {
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return &PolicyError{
				Code:    ErrCodeInvalidParams,
				Message: "AppName must not contain NUL or control characters",
			}
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return &PolicyError{
			Code:    ErrCodeInvalidParams,
			Message: "missing required argument AppName",
		}
	}
	return checkBlockedAppCandidates(trimmed)
}

// CheckAppNameAllowed validates an application name or resolved executable path before launch.
func CheckAppNameAllowed(raw string) error {
	if err := CheckWindowQueryAllowed(raw); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(raw)
	if strings.ContainsAny(trimmed, `"<>|?*`) {
		return &PolicyError{
			Code:    ErrCodeInvalidParams,
			Message: "AppName must not contain quotes or invalid filename characters",
		}
	}
	if strings.Contains(trimmed, "://") {
		return &PolicyError{
			Code:    ErrCodeInvalidParams,
			Message: "AppName must be an application name, not a URI",
		}
	}
	normSlash := strings.ReplaceAll(trimmed, `\`, "/")
	for seg := range strings.SplitSeq(normSlash, "/") {
		if seg == ".." {
			return &PolicyError{
				Code:    ErrCodeSecurityBlocked,
				Message: fmt.Sprintf("AppName %q must not contain path traversal segments", trimmed),
			}
		}
	}
	fields := strings.Fields(trimmed)
	for i, tok := range fields {
		// Allow standalone infix "-" (e.g. window titles like "next - Thunar").
		if tok == "-" && i > 0 && i < len(fields)-1 {
			continue
		}
		if strings.HasPrefix(tok, "-") {
			return &PolicyError{
				Code:    ErrCodeSecurityBlocked,
				Message: fmt.Sprintf("AppName %q must not contain command-line flags", trimmed),
			}
		}
	}
	return checkBlockedAppCandidates(trimmed)
}

// CheckClipboardWriteAllowed validates text written via set_clipboard (1.30.5 parity: non-empty, <=64 KiB, valid UTF-8, safe text).
func CheckClipboardWriteAllowed(text string) error {
	if text == "" {
		return &PolicyError{
			Code:    ErrCodeInvalidParams,
			Message: "missing required argument text",
		}
	}
	if len(text) > MaxClipboardBytes {
		return &PolicyError{
			Code:    ErrCodeInvalidParams,
			Message: fmt.Sprintf("clipboard text exceeds maximum size of %d bytes", MaxClipboardBytes),
		}
	}
	if !utf8.ValidString(text) {
		return &PolicyError{
			Code:    ErrCodeInvalidParams,
			Message: "clipboard text must be valid UTF-8",
		}
	}
	return CheckTypedTextAllowed(text)
}

var restrictedOpenFileDirs = []string{
	"/etc",
	"/proc",
	"/sys",
	"/dev",
	"/boot",
	"/root",
	"/sbin",
	"/usr/sbin",
	"/var/lib",
}

var restrictedOpenFilePathSegments = map[string]bool{
	".ssh":    true,
	".gnupg":  true,
	".aws":    true,
	".kube":   true,
	".azure":  true,
	".gemini": true,
	"appdata": true,
}

var restrictedOpenFileSubpaths = []string{
	"/.config/gcloud",
	"/.docker/config.json",
	"/.git/hooks",
	"/.git/config",
}

var restrictedOpenFileNames = map[string]bool{
	".env":                          true,
	".envrc":                        true,
	".netrc":                        true,
	"_netrc":                        true,
	".npmrc":                        true,
	".pypirc":                       true,
	".gitcookies":                   true,
	".git-credentials":              true,
	".bashrc":                       true,
	".bash_profile":                 true,
	".zshrc":                        true,
	".zprofile":                     true,
	".profile":                      true,
	"microsoft.powershell_profile.ps1": true,
	"microsoft.vscode_profile.ps1":     true,
	"profile.ps1":                   true,
	"id_rsa":                        true,
	"id_ed25519":                    true,
	"id_ecdsa":                      true,
	"id_dsa":                        true,
	"authorized_keys":               true,
	"known_hosts":                   true,
}

// blockedOpenFileExtensions matches upstream 1.30.5 open_file 105-extension denylist
// plus Linux executable/launcher extensions (.desktop, .appimage).
var blockedOpenFileExtensions = map[string]bool{
	".exe": true, ".dll": true, ".sys": true, ".ocx": true, ".drv": true,
	".scr": true, ".com": true, ".pif": true, ".msi": true, ".msp": true,
	".mst": true, ".msix": true, ".msixbundle": true, ".appx": true, ".appxbundle": true,
	".cab": true, ".bat": true, ".cmd": true, ".ps1": true, ".psm1": true,
	".psd1": true, ".ps1xml": true, ".pssc": true, ".cdxml": true, ".vbs": true,
	".vbe": true, ".js": true, ".jse": true, ".wsf": true, ".wsh": true,
	".wsc": true, ".sct": true, ".hta": true, ".msh": true, ".msh1": true,
	".msh2": true, ".mshxml": true, ".sh": true, ".bash": true, ".zsh": true,
	".py": true, ".pyw": true, ".pyc": true, ".rb": true, ".pl": true,
	".jar": true, ".jnlp": true, ".lnk": true, ".url": true, ".website": true,
	".scf": true, ".inf": true, ".ins": true, ".isp": true, ".job": true,
	".reg": true, ".msc": true, ".cpl": true, ".chm": true, ".hlp": true,
	".shs": true, ".shb": true, ".appref-ms": true, ".application": true, ".diagcab": true,
	".gadget": true, ".settingcontent-ms": true, ".library-ms": true, ".searchconnector-ms": true,
	".theme": true, ".themepack": true, ".deskthemepack": true, ".iso": true, ".img": true,
	".vhd": true, ".vhdx": true, ".cer": true, ".crt": true, ".der": true,
	".pfx": true, ".p12": true, ".ade": true, ".adp": true, ".bas": true,
	".mdb": true, ".mde": true, ".ops": true, ".pcd": true, ".prg": true,
	".vxd": true, ".docm": true, ".xlsm": true, ".pptm": true, ".dotm": true,
	".xltm": true, ".potm": true, ".xlam": true, ".ppam": true, ".docb": true,
	".html": true, ".htm": true, ".mht": true, ".mhtml": true, ".xhtml": true,
	".svg": true,
	// Linux desktop launchers / bundles.
	".desktop": true, ".appimage": true,
}

func isRestrictedOpenFilePath(p string) string {
	clean := filepath.Clean(p)
	cleanLower := strings.ToLower(filepath.ToSlash(clean))
	for _, dir := range restrictedOpenFileDirs {
		if clean == dir || strings.HasPrefix(clean, dir+"/") {
			return fmt.Sprintf("opening files in restricted directory %q is blocked", dir)
		}
	}
	for _, sub := range restrictedOpenFileSubpaths {
		if strings.HasSuffix(cleanLower, sub) || strings.Contains(cleanLower, sub+"/") {
			return fmt.Sprintf("opening sensitive path %q is blocked", strings.TrimPrefix(sub, "/"))
		}
	}
	base := strings.ToLower(filepath.Base(clean))
	if restrictedOpenFileNames[base] || strings.HasPrefix(base, ".env.") {
		return fmt.Sprintf("opening sensitive file %q is blocked", filepath.Base(clean))
	}
	for seg := range strings.SplitSeq(cleanLower, "/") {
		if restrictedOpenFilePathSegments[seg] {
			return fmt.Sprintf("opening files inside sensitive directory %q is blocked", seg)
		}
	}
	return ""
}

func checkOpenFileExtensionAllowed(p string) error {
	base := filepath.Base(p)
	ext := strings.ToLower(filepath.Ext(base))
	// Leading dot on a hidden file without another dot (e.g. ".foo") is not a file extension.
	if ext == "" || ext == base {
		return &PolicyError{
			Code:    ErrCodeInvalidParams,
			Message: "file path must include a file extension",
		}
	}
	if blockedOpenFileExtensions[ext] {
		return &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: fmt.Sprintf("open_file is blocked for %q files", ext),
		}
	}
	return nil
}

func expandOpenFileHome(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", &PolicyError{
				Code:    ErrCodeInvalidParams,
				Message: "unable to resolve home directory for path",
			}
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return p, nil
}

// CheckOpenFilePathAllowed validates a local path for open_file and returns the resolved path.
func CheckOpenFilePathAllowed(raw string) (string, error) {
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", &PolicyError{
				Code:    ErrCodeInvalidParams,
				Message: "path must not contain NUL or control characters",
			}
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", &PolicyError{
			Code:    ErrCodeInvalidParams,
			Message: "missing required argument path",
		}
	}
	if strings.ContainsAny(trimmed, `<>|?*"`) {
		return "", &PolicyError{
			Code:    ErrCodeInvalidParams,
			Message: "path contains invalid characters",
		}
	}
	if strings.Contains(trimmed, "://") {
		return "", &PolicyError{
			Code:    ErrCodeSecurityBlocked,
			Message: "open_file requires a local file path, not a URI",
		}
	}
	normSlash := strings.ReplaceAll(trimmed, `\`, "/")
	for seg := range strings.SplitSeq(normSlash, "/") {
		if seg == ".." {
			return "", &PolicyError{
				Code:    ErrCodeSecurityBlocked,
				Message: "open_file path must not contain path traversal segments",
			}
		}
	}
	expanded, err := expandOpenFileHome(trimmed)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(expanded) {
		return "", &PolicyError{
			Code:    ErrCodeInvalidParams,
			Message: "open_file requires an absolute file path or ~/ path",
		}
	}
	absPath := filepath.Clean(expanded)
	if reason := isRestrictedOpenFilePath(absPath); reason != "" {
		return "", &PolicyError{Code: ErrCodeSecurityBlocked, Message: reason}
	}
	if err := checkOpenFileExtensionAllowed(absPath); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", &PolicyError{
				Code:    ErrCodeInvalidParams,
				Message: fmt.Sprintf("file does not exist: %s", trimmed),
			}
		}
		return "", &PolicyError{
			Code:    ErrCodeOther,
			Message: fmt.Sprintf("resolving path %q: %v", trimmed, err),
		}
	}
	if reason := isRestrictedOpenFilePath(resolved); reason != "" {
		return "", &PolicyError{Code: ErrCodeSecurityBlocked, Message: reason}
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", &PolicyError{
			Code:    ErrCodeOther,
			Message: fmt.Sprintf("stat %q: %v", trimmed, err),
		}
	}
	if info.IsDir() {
		return "", &PolicyError{
			Code:    ErrCodeInvalidParams,
			Message: "open_file requires a file path, not a directory",
		}
	}
	if err := checkOpenFileExtensionAllowed(resolved); err != nil {
		return "", err
	}
	return resolved, nil
}
