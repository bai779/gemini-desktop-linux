package cua

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type windowSwitcher interface {
	ListWindows(ctx context.Context) ([]WindowInfo, error)
	ActivateWindow(ctx context.Context, win WindowInfo) error
	SelfPIDs() map[int]bool
}

type desktopEntry struct {
	ID       string
	Name     string
	Exec     string
	Hidden   bool
	Terminal bool
	Path     string
}

var friendlyAppAliases = map[string][]string{
	"chrome":             {"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"},
	"google chrome":      {"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"},
	"edge":               {"microsoft-edge", "microsoft-edge-stable"},
	"microsoft edge":     {"microsoft-edge", "microsoft-edge-stable"},
	"firefox":            {"firefox", "firefox-esr"},
	"vscode":             {"code", "code-oss", "codium", "visual studio code"},
	"visual studio code": {"code", "code-oss", "codium", "visual studio code"},
	"calc":               {"gnome-calculator", "kcalc", "galculator", "qalculate-gtk", "calculator"},
	"calculator":         {"gnome-calculator", "kcalc", "galculator", "qalculate-gtk", "calculator"},
	"notepad":            {"gnome-text-editor", "gedit", "kate", "mousepad", "pluma", "featherpad", "text editor"},
	"text editor":        {"gnome-text-editor", "gedit", "kate", "mousepad", "pluma", "featherpad", "text editor"},
	"files":              {"org.gnome.nautilus", "nautilus", "dolphin", "thunar", "nemo", "pcmanfm", "files"},
	"explorer":           {"org.gnome.nautilus", "nautilus", "dolphin", "thunar", "nemo", "pcmanfm", "files"},
	"word":               {"libreoffice-writer", "libreoffice writer", "lowriter"},
	"excel":              {"libreoffice-calc", "libreoffice calc", "localc"},
	"powerpoint":         {"libreoffice-impress", "libreoffice impress", "loimpress"},
	"paint":              {"gimp", "pinta", "kolourpaint", "krita", "drawing"},
}

func desktopSearchDirs() []string {
	var dirs []string
	if xdgData := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdgData != "" {
		dirs = append(dirs, filepath.Join(xdgData, "applications"))
	} else if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "share", "applications"))
		dirs = append(dirs, filepath.Join(home, ".local", "share", "flatpak", "exports", "share", "applications"))
	}
	if xdgDirs := strings.TrimSpace(os.Getenv("XDG_DATA_DIRS")); xdgDirs != "" {
		for _, d := range filepath.SplitList(xdgDirs) {
			if strings.TrimSpace(d) != "" {
				dirs = append(dirs, filepath.Join(d, "applications"))
			}
		}
	} else {
		dirs = append(dirs,
			"/usr/local/share/applications",
			"/usr/share/applications",
			"/var/lib/flatpak/exports/share/applications",
		)
	}
	return dirs
}

func parseDesktopFile(path string) (desktopEntry, bool) {
	f, err := os.Open(path)
	if err != nil {
		return desktopEntry{}, false
	}
	defer f.Close()

	base := strings.TrimSuffix(filepath.Base(path), ".desktop")
	entry := desktopEntry{
		ID:   strings.ToLower(base),
		Path: path,
	}
	inMain := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inMain = line == "[Desktop Entry]"
			continue
		}
		if !inMain {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "Type":
			if v != "Application" {
				return desktopEntry{}, false
			}
		case "Name":
			if entry.Name == "" {
				entry.Name = v
			}
		case "Exec":
			entry.Exec = v
		case "Hidden", "NoDisplay":
			if strings.EqualFold(v, "true") {
				entry.Hidden = true
			}
		case "Terminal":
			if strings.EqualFold(v, "true") {
				entry.Terminal = true
			}
		}
	}
	if entry.Exec == "" || entry.Hidden {
		return desktopEntry{}, false
	}
	return entry, true
}

func splitDesktopExec(raw string) []string {
	var args []string
	var cur strings.Builder
	inToken := false
	var quote rune
	escaped := false

	for _, r := range raw {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			inToken = true
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			inToken = true
			continue
		}
		if r == '"' || r == '\'' {
			quote = r
			inToken = true
			continue
		}
		if r == ' ' || r == '\t' {
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteRune(r)
		inToken = true
	}
	if inToken {
		args = append(args, cur.String())
	}

	// Strip freedesktop field codes (%u, %U, %f, %F, %i, %c, %k, etc.).
	clean := make([]string, 0, len(args))
	for i, a := range args {
		if i > 0 && len(a) == 2 && a[0] == '%' {
			continue
		}
		if a == "env" && i == 0 {
			continue
		}
		clean = append(clean, a)
	}
	return clean
}

func findDesktopApp(query string, dirs []string) ([]string, desktopEntry, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	candidates := []string{q}
	if aliases, ok := friendlyAppAliases[q]; ok {
		candidates = append(candidates, aliases...)
	}

	var entries []desktopEntry
	seen := map[string]bool{}
	for _, dir := range dirs {
		items, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, item := range items {
			if item.IsDir() || !strings.HasSuffix(item.Name(), ".desktop") {
				continue
			}
			full := filepath.Join(dir, item.Name())
			if seen[item.Name()] {
				continue
			}
			ent, ok := parseDesktopFile(full)
			if !ok {
				continue
			}
			seen[item.Name()] = true
			entries = append(entries, ent)
		}
	}

	// Exact ID / Name match first, then substring match.
	for _, cand := range candidates {
		for _, ent := range entries {
			if ent.ID == cand || strings.EqualFold(ent.Name, cand) || strings.HasSuffix(ent.ID, "."+cand) {
				if ent.Terminal && !allowTerminals() {
					return nil, ent, &PolicyError{Code: ErrCodeSecurityBlocked, Message: fmt.Sprintf("refusing to launch terminal application %q", ent.Name)}
				}
				argv := splitDesktopExec(ent.Exec)
				if len(argv) > 0 {
					return argv, ent, nil
				}
			}
		}
	}
	for _, cand := range candidates {
		for _, ent := range entries {
			if strings.Contains(ent.ID, cand) || strings.Contains(strings.ToLower(ent.Name), cand) {
				if ent.Terminal && !allowTerminals() {
					return nil, ent, &PolicyError{Code: ErrCodeSecurityBlocked, Message: fmt.Sprintf("refusing to launch terminal application %q", ent.Name)}
				}
				argv := splitDesktopExec(ent.Exec)
				if len(argv) > 0 {
					return argv, ent, nil
				}
			}
		}
	}

	// Fallback: direct binary on PATH if allowed by policy.
	for _, cand := range candidates {
		if binPath, err := exec.LookPath(cand); err == nil {
			if perr := CheckAppNameAllowed(binPath); perr != nil {
				return nil, desktopEntry{}, perr
			}
			return []string{binPath}, desktopEntry{Name: filepath.Base(binPath)}, nil
		}
	}
	return nil, desktopEntry{}, fmt.Errorf("application %q not found", query)
}

func userHomeOrRoot() string {
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		return home
	}
	return "/"
}

func expandAppCandidates(query string, extraCandidates []string) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	add(q)
	if aliases, ok := friendlyAppAliases[q]; ok {
		for _, a := range aliases {
			add(a)
		}
	}
	for _, ex := range extraCandidates {
		add(ex)
	}
	return out
}

func splitQueryWords(q string) []string {
	var words []string
	for _, tok := range strings.Fields(q) {
		if tok == "-" {
			continue
		}
		if len(tok) >= 2 {
			words = append(words, tok)
		}
	}
	return words
}

func matchWindowScore(query string, extraCandidates []string, win WindowInfo) int {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 0
	}
	titleTrim := strings.TrimSpace(win.Title)
	titleLower := strings.ToLower(titleTrim)
	appLower := strings.ToLower(strings.TrimSpace(win.AppName))
	classLower := strings.ToLower(strings.TrimSpace(win.Class))
	exeBase := ""
	if strings.TrimSpace(win.ExePath) != "" {
		exeBase = strings.ToLower(filepath.Base(strings.TrimSpace(win.ExePath)))
	}

	if titleTrim != "" && strings.EqualFold(titleTrim, strings.TrimSpace(query)) {
		return 1000
	}
	if len(q) >= 2 && titleLower != "" && strings.Contains(titleLower, q) {
		return 800
	}

	cands := expandAppCandidates(query, extraCandidates)
	for _, cand := range cands {
		if (appLower != "" && appLower == cand) ||
			(classLower != "" && classLower == cand) ||
			(exeBase != "" && exeBase == cand) {
			return 700
		}
	}

	words := splitQueryWords(q)
	if len(words) >= 2 {
		hay := titleLower + " " + appLower + " " + classLower
		allMatch := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				allMatch = false
				break
			}
		}
		if allMatch {
			return 600
		}
	}

	for _, cand := range cands {
		if len(cand) < 3 {
			continue
		}
		if (appLower != "" && strings.Contains(appLower, cand)) ||
			(classLower != "" && strings.Contains(classLower, cand)) ||
			(exeBase != "" && strings.Contains(exeBase, cand)) {
			return 500
		}
	}
	return 0
}

func findBestMatchingWindow(query string, extraCandidates []string, wins []WindowInfo, selfPIDs map[int]bool) (WindowInfo, bool) {
	bestScore := 0
	var best WindowInfo
	for _, w := range wins {
		if CheckWindowAllowed(w, selfPIDs) != nil {
			continue
		}
		score := matchWindowScore(query, extraCandidates, w)
		if score > bestScore {
			bestScore = score
			best = w
		}
	}
	return best, bestScore > 0
}

func launchLinuxApp(ctx context.Context, appName string, activeWinFn func(context.Context) (WindowInfo, error), switcher windowSwitcher) (WindowInfo, error) {
	if err := CheckAppNameAllowed(appName); err != nil {
		return WindowInfo{}, err
	}
	argv, ent, lookupErr := findDesktopApp(appName, desktopSearchDirs())
	if lookupErr != nil {
		var pe *PolicyError
		if errors.As(lookupErr, &pe) {
			return WindowInfo{}, lookupErr
		}
	}
	var extraCandidates []string
	if lookupErr == nil {
		if ent.ID != "" {
			extraCandidates = append(extraCandidates, ent.ID)
		}
		if ent.Name != "" {
			extraCandidates = append(extraCandidates, ent.Name)
		}
		if len(argv) > 0 && argv[0] != "" {
			extraCandidates = append(extraCandidates, filepath.Base(argv[0]))
		}
	}

	var selfPIDs map[int]bool
	var initialWins []WindowInfo
	var listErr error
	if switcher != nil {
		selfPIDs = switcher.SelfPIDs()
		initialWins, listErr = switcher.ListWindows(ctx)
		if listErr == nil {
			if best, found := findBestMatchingWindow(appName, extraCandidates, initialWins, selfPIDs); found {
				if err := switcher.ActivateWindow(ctx, best); err != nil {
					return WindowInfo{}, err
				}
				if activeWinFn != nil {
					if cur, werr := activeWinFn(ctx); werr == nil && CheckWindowAllowed(cur, selfPIDs) == nil {
						return cur, nil
					}
				}
				return best, nil
			}
		}
	}

	if lookupErr != nil {
		return WindowInfo{}, lookupErr
	}
	if len(argv) == 0 {
		return WindowInfo{}, fmt.Errorf("application %q has empty Exec command", appName)
	}
	if err := CheckAppNameAllowed(filepath.Base(argv[0])); err != nil {
		return WindowInfo{}, err
	}

	beforeIDs := make(map[uint64]bool, len(initialWins))
	if listErr == nil {
		for _, w := range initialWins {
			if w.ID != 0 {
				beforeIDs[w.ID] = true
			}
		}
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = userHomeOrRoot()
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return WindowInfo{}, fmt.Errorf("launching %q: %w", appName, err)
	}
	spawnedPID := 0
	if cmd.Process != nil {
		spawnedPID = cmd.Process.Pid
		_ = cmd.Process.Release()
	}

	win := WindowInfo{AppName: ent.Name}
	if win.AppName == "" {
		win.AppName = appName
	}

	deadline := time.Now().Add(3000 * time.Millisecond)
	for time.Now().Before(deadline) {
		if err := sleepContext(ctx, 150*time.Millisecond); err != nil {
			break
		}
		if activeWinFn != nil {
			if cur, werr := activeWinFn(ctx); werr == nil && CheckWindowAllowed(cur, selfPIDs) == nil {
				if (spawnedPID > 0 && cur.PID == spawnedPID) || matchWindowScore(appName, extraCandidates, cur) > 0 {
					return cur, nil
				}
			}
		}
		if switcher != nil {
			curWins, lerr := switcher.ListWindows(ctx)
			if lerr == nil {
				var cand WindowInfo
				found := false
				for _, w := range curWins {
					if w.ID != 0 && !beforeIDs[w.ID] && CheckWindowAllowed(w, selfPIDs) == nil {
						cand = w
						found = true
						break
					}
				}
				if !found {
					cand, found = findBestMatchingWindow(appName, extraCandidates, curWins, selfPIDs)
				}
				if found {
					if aerr := switcher.ActivateWindow(ctx, cand); aerr == nil {
						if activeWinFn != nil {
							if cur, werr := activeWinFn(ctx); werr == nil && CheckWindowAllowed(cur, selfPIDs) == nil {
								return cur, nil
							}
						}
						return cand, nil
					}
				}
			}
		}
	}

	if activeWinFn != nil {
		if cur, werr := activeWinFn(ctx); werr == nil {
			if cur.PID > 0 && selfPIDs[cur.PID] {
				return WindowInfo{}, &PolicyError{
					Code:    ErrCodeExecutionFailed,
					Message: fmt.Sprintf("launched %q, but input focus remained on the Gemini window (%s); try open_app again or click the window", appName, describeWindow(cur)),
				}
			}
			if CheckWindowAllowed(cur, selfPIDs) == nil {
				return cur, nil
			}
		}
	}
	return win, nil
}
