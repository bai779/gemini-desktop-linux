package cua

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ExecCmdRunner is the real OS CmdRunner using os/exec.
type ExecCmdRunner struct{}

func (ExecCmdRunner) LookPath(file string) (string, error) {
	return exec.LookPath(file)
}

func (ExecCmdRunner) Run(ctx context.Context, name string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return out.Bytes(), fmt.Errorf("%s %s: %w (%s)", name, strings.Join(args, " "), err, msg)
		}
		return out.Bytes(), fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out.Bytes(), nil
}

func (ExecCmdRunner) StartDetached(ctx context.Context, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.Stdin = nil
	return cmd.Start()
}

// LinuxBackend implements Backend on Linux X11 (XFCE/X11) using xdotool, scrot/import/ffmpeg,
// xclip/xsel, xdg-open/.desktop files, AT-SPI2 via Python, and Node/Python script execution.
type LinuxBackend struct {
	Runner      CmdRunner
	DesktopDirs []string
	Display     string
}

// NewLinuxBackend creates a LinuxBackend using standard OS tools and XDG .desktop search paths.
func NewLinuxBackend() *LinuxBackend {
	home, _ := os.UserHomeDir()
	dirs := []string{
		"/usr/share/applications",
		"/usr/local/share/applications",
	}
	if home != "" {
		dirs = append([]string{filepath.Join(home, ".local/share/applications")}, dirs...)
	}
	display := os.Getenv("DISPLAY")
	if display == "" {
		display = ":0"
	}
	return &LinuxBackend{
		Runner:      ExecCmdRunner{},
		DesktopDirs: dirs,
		Display:     display,
	}
}

func (b *LinuxBackend) runner() CmdRunner {
	if b.Runner != nil {
		return b.Runner
	}
	return ExecCmdRunner{}
}

func (b *LinuxBackend) requireTool(name string) (string, error) {
	p, err := b.runner().LookPath(name)
	if err != nil {
		return "", fmt.Errorf("required Linux CUA tool %q not found in PATH", name)
	}
	return p, nil
}

// ScreenSize queries X11 display geometry via xdotool getdisplaygeometry.
func (b *LinuxBackend) ScreenSize(ctx context.Context) (ScreenGeometry, error) {
	if _, err := b.requireTool("xdotool"); err != nil {
		return ScreenGeometry{Width: 1920, Height: 1080}, nil
	}
	out, err := b.runner().Run(ctx, "xdotool", nil, "getdisplaygeometry")
	if err != nil {
		return ScreenGeometry{Width: 1920, Height: 1080}, nil
	}
	fields := strings.Fields(string(out))
	if len(fields) >= 2 {
		w, err1 := strconv.Atoi(fields[0])
		h, err2 := strconv.Atoi(fields[1])
		if err1 == nil && err2 == nil && w > 0 && h > 0 {
			return ScreenGeometry{Width: w, Height: h}, nil
		}
	}
	return ScreenGeometry{Width: 1920, Height: 1080}, nil
}

func (b *LinuxBackend) Click(ctx context.Context, px, py int, button int, count int) error {
	if _, err := b.requireTool("xdotool"); err != nil {
		return err
	}
	if count <= 0 {
		count = 1
	}
	args := []string{
		"mousemove", "--sync", strconv.Itoa(px), strconv.Itoa(py),
		"click", "--repeat", strconv.Itoa(count), strconv.Itoa(button),
	}
	_, err := b.runner().Run(ctx, "xdotool", nil, args...)
	return err
}

func (b *LinuxBackend) MouseDown(ctx context.Context, px, py int, button int) error {
	if _, err := b.requireTool("xdotool"); err != nil {
		return err
	}
	args := []string{
		"mousemove", "--sync", strconv.Itoa(px), strconv.Itoa(py),
		"mousedown", strconv.Itoa(button),
	}
	_, err := b.runner().Run(ctx, "xdotool", nil, args...)
	return err
}

func (b *LinuxBackend) MouseUp(ctx context.Context, px, py int, button int) error {
	if _, err := b.requireTool("xdotool"); err != nil {
		return err
	}
	args := []string{
		"mousemove", "--sync", strconv.Itoa(px), strconv.Itoa(py),
		"mouseup", strconv.Itoa(button),
	}
	_, err := b.runner().Run(ctx, "xdotool", nil, args...)
	return err
}

func (b *LinuxBackend) Move(ctx context.Context, px, py int) error {
	if _, err := b.requireTool("xdotool"); err != nil {
		return err
	}
	_, err := b.runner().Run(ctx, "xdotool", nil, "mousemove", "--sync", strconv.Itoa(px), strconv.Itoa(py))
	return err
}

func (b *LinuxBackend) DragAndDrop(ctx context.Context, startX, startY, endX, endY int) error {
	if _, err := b.requireTool("xdotool"); err != nil {
		return err
	}
	args := []string{
		"mousemove", "--sync", strconv.Itoa(startX), strconv.Itoa(startY),
		"mousedown", "1",
		"mousemove", "--sync", strconv.Itoa(endX), strconv.Itoa(endY),
		"mouseup", "1",
	}
	_, err := b.runner().Run(ctx, "xdotool", nil, args...)
	return err
}

func (b *LinuxBackend) Scroll(ctx context.Context, px, py int, direction string, clicks int) error {
	if _, err := b.requireTool("xdotool"); err != nil {
		return err
	}
	if clicks <= 0 {
		clicks = 3
	}
	var btn string
	switch strings.ToLower(direction) {
	case "up":
		btn = "4"
	case "down":
		btn = "5"
	case "left":
		btn = "6"
	case "right":
		btn = "7"
	default:
		return fmt.Errorf("invalid scroll direction %q: must be up, down, left, or right", direction)
	}
	args := []string{
		"mousemove", "--sync", strconv.Itoa(px), strconv.Itoa(py),
		"click", "--repeat", strconv.Itoa(clicks), btn,
	}
	_, err := b.runner().Run(ctx, "xdotool", nil, args...)
	return err
}

func (b *LinuxBackend) Type(ctx context.Context, text string, pressEnter bool) error {
	if _, err := b.requireTool("xdotool"); err != nil {
		return err
	}
	if text != "" {
		if _, err := b.runner().Run(ctx, "xdotool", nil, "type", "--clearmodifiers", "--delay", "12", "--", text); err != nil {
			return err
		}
	}
	if pressEnter {
		_, err := b.runner().Run(ctx, "xdotool", nil, "key", "--clearmodifiers", "Return")
		return err
	}
	return nil
}

func (b *LinuxBackend) PressKey(ctx context.Context, keySym string) error {
	if _, err := b.requireTool("xdotool"); err != nil {
		return err
	}
	_, err := b.runner().Run(ctx, "xdotool", nil, "key", "--clearmodifiers", keySym)
	return err
}

func (b *LinuxBackend) KeyDown(ctx context.Context, keySym string) error {
	if _, err := b.requireTool("xdotool"); err != nil {
		return err
	}
	_, err := b.runner().Run(ctx, "xdotool", nil, "keydown", keySym)
	return err
}

func (b *LinuxBackend) KeyUp(ctx context.Context, keySym string) error {
	if _, err := b.requireTool("xdotool"); err != nil {
		return err
	}
	_, err := b.runner().Run(ctx, "xdotool", nil, "keyup", keySym)
	return err
}

func (b *LinuxBackend) Hotkey(ctx context.Context, keySyms []string) error {
	if _, err := b.requireTool("xdotool"); err != nil {
		return err
	}
	combo := strings.Join(keySyms, "+")
	_, err := b.runner().Run(ctx, "xdotool", nil, "key", "--clearmodifiers", combo)
	return err
}

// Screenshot captures the root X11 screen as PNG bytes using import, scrot, or ffmpeg.
func (b *LinuxBackend) Screenshot(ctx context.Context) ([]byte, error) {
	r := b.runner()

	// Prefer ImageMagick `import -window root png:-` (stdout streaming, no temp file needed).
	if _, err := r.LookPath("import"); err == nil {
		out, err := r.Run(ctx, "import", nil, "-window", "root", "png:-")
		if err == nil && len(out) > 0 {
			return out, nil
		}
	}

	// Fallback: scrot to stdout (`scrot -o -` on modern scrot, or temp file inside user cache dir).
	if _, err := r.LookPath("scrot"); err == nil {
		out, err := r.Run(ctx, "scrot", nil, "-o", "-")
		if err == nil && len(out) > 0 {
			return out, nil
		}
	}

	// Fallback: ffmpeg x11grab single frame to PNG stdout.
	if _, err := r.LookPath("ffmpeg"); err == nil {
		display := b.Display
		if display == "" {
			display = ":0"
		}
		out, err := r.Run(ctx, "ffmpeg", nil,
			"-loglevel", "error",
			"-f", "x11grab",
			"-i", display,
			"-frames:v", "1",
			"-f", "image2pipe",
			"-vcodec", "png",
			"-",
		)
		if err == nil && len(out) > 0 {
			return out, nil
		}
	}

	return nil, errors.New("no Linux screenshot tool available (tried import, scrot, ffmpeg)")
}

// DesktopApp describes a parsed XDG .desktop entry.
type DesktopApp struct {
	ID   string
	Name string
	Exec string
}

// OpenApp launches a Linux application by display name, desktop ID, bundle-like ID, or "default_web_browser".
func (b *LinuxBackend) OpenApp(ctx context.Context, appName string) (string, error) {
	appName = strings.TrimSpace(appName)
	if appName == "" {
		return "", errors.New("AppName is required")
	}
	r := b.runner()

	if strings.EqualFold(appName, "default_web_browser") {
		if _, err := r.LookPath("xdg-settings"); err == nil {
			if out, err := r.Run(ctx, "xdg-settings", nil, "get", "default-web-browser"); err == nil {
				desktopID := strings.TrimSpace(string(out))
				if desktopID != "" {
					if _, gerr := r.LookPath("gtk-launch"); gerr == nil {
						if err := r.StartDetached(ctx, "gtk-launch", desktopID); err == nil {
							return desktopID, nil
						}
					}
				}
			}
		}
		if _, err := r.LookPath("xdg-open"); err == nil {
			if err := r.StartDetached(ctx, "xdg-open", "about:blank"); err == nil {
				return "default_web_browser", nil
			}
		}
		for _, bin := range []string{"google-chrome", "chromium", "firefox"} {
			if _, err := r.LookPath(bin); err == nil {
				if err := r.StartDetached(ctx, bin); err == nil {
					return bin, nil
				}
			}
		}
		return "", errors.New("unable to launch default_web_browser (xdg-settings/xdg-open not available)")
	}

	// Scan XDG .desktop entries.
	matches := b.FindDesktopApps(appName)
	if len(matches) == 1 {
		app := matches[0]
		if _, err := r.LookPath("gtk-launch"); err == nil {
			if err := r.StartDetached(ctx, "gtk-launch", app.ID); err == nil {
				return app.Name, nil
			}
		}
		cmdParts := parseDesktopExec(app.Exec)
		if len(cmdParts) > 0 {
			if err := r.StartDetached(ctx, cmdParts[0], cmdParts[1:]...); err == nil {
				return app.Name, nil
			}
		}
	} else if len(matches) > 1 {
		ids := make([]string, 0, len(matches))
		for _, m := range matches {
			ids = append(ids, m.ID)
		}
		return "", fmt.Errorf("There are multiple matching apps: %s", strings.Join(ids, ", "))
	}

	// Fallback: direct binary lookup (handling bundle-like suffix e.g. com.google.Chrome -> google-chrome).
	candidates := []string{appName, strings.ToLower(appName)}
	if strings.Contains(appName, ".") {
		parts := strings.Split(strings.ToLower(appName), ".")
		last := parts[len(parts)-1]
		candidates = append(candidates, last)
		if len(parts) >= 2 {
			candidates = append(candidates, parts[len(parts)-2]+"-"+last)
		}
	}
	for _, c := range candidates {
		if _, err := r.LookPath(c); err == nil {
			if err := r.StartDetached(ctx, c); err == nil {
				return c, nil
			}
		}
	}
	return "", fmt.Errorf("application %q not found", appName)
}

// FindDesktopApps searches configured .desktop directories for matching apps.
func (b *LinuxBackend) FindDesktopApps(query string) []DesktopApp {
	qLower := strings.ToLower(strings.TrimSpace(query))
	var exact, partial []DesktopApp
	seen := make(map[string]bool)

	for _, dir := range b.DesktopDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".desktop") {
				continue
			}
			id := strings.TrimSuffix(ent.Name(), ".desktop")
			if seen[id] {
				continue
			}
			app, ok := parseDesktopFile(filepath.Join(dir, ent.Name()), id)
			if !ok {
				continue
			}
			seen[id] = true
			idLower := strings.ToLower(app.ID)
			nameLower := strings.ToLower(app.Name)
			if idLower == qLower || nameLower == qLower || idLower+".desktop" == qLower {
				exact = append(exact, app)
			} else if strings.Contains(nameLower, qLower) || strings.Contains(idLower, qLower) {
				partial = append(partial, app)
			}
		}
	}
	if len(exact) > 0 {
		return exact
	}
	return partial
}

func parseDesktopFile(path, id string) (DesktopApp, bool) {
	f, err := os.Open(path)
	if err != nil {
		return DesktopApp{}, false
	}
	defer f.Close()

	var app DesktopApp
	app.ID = id
	inDesktopEntry := false
	noDisplay := false
	hidden := false

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inDesktopEntry = (line == "[Desktop Entry]")
			continue
		}
		if !inDesktopEntry {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Name":
			app.Name = strings.TrimSpace(v)
		case "Exec":
			app.Exec = strings.TrimSpace(v)
		case "NoDisplay":
			noDisplay = strings.EqualFold(strings.TrimSpace(v), "true")
		case "Hidden":
			hidden = strings.EqualFold(strings.TrimSpace(v), "true")
		}
	}
	if noDisplay || hidden || app.Name == "" || app.Exec == "" {
		return DesktopApp{}, false
	}
	return app, true
}

func parseDesktopExec(execLine string) []string {
	fields := strings.Fields(execLine)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		// Strip Desktop Entry field codes (%u, %U, %f, %F, %i, %c, %k, etc.).
		if len(f) == 2 && f[0] == '%' {
			continue
		}
		out = append(out, strings.Trim(f, `"`))
	}
	return out
}

const atspiHelperScript = `
import json, sys
mode = sys.argv[1] if len(sys.argv) > 1 else "screen"
screen_w = int(sys.argv[2]) if len(sys.argv) > 2 else 1920
screen_h = int(sys.argv[3]) if len(sys.argv) > 3 else 1080
try:
    import gi
    gi.require_version("Atspi", "2.0")
    from gi.repository import Atspi
except Exception as e:
    print(json.dumps({"error": f"AT-SPI2 unavailable: {e}"}))
    sys.exit(0)

def norm(v, total):
    if total <= 1:
        return 0
    r = int(round(v * 999.0 / (total - 1)))
    return max(0, min(999, r))

desktop = Atspi.get_desktop(0)
lines = []
som = []
interactive_roles = {
    "push button", "toggle button", "check box", "radio button", "menu item",
    "link", "text", "entry", "password text", "combo box", "page tab",
    "slider", "spin button", "list item", "tree item", "icon", "button"
}

def walk(node, depth=0):
    if node is None or depth > 12 or len(lines) > 400:
        return
    try:
        role = node.get_role_name() or ""
        name = (node.get_name() or "").strip()
        comp = node.get_component_iface()
        ext = None
        if comp is not None:
            rect = comp.get_extents(Atspi.CoordType.SCREEN)
            if rect.width > 0 and rect.height > 0:
                ext = (rect.x, rect.y, rect.width, rect.height)
        if name or role in interactive_roles:
            indent = "  " * depth
            pos = ""
            if ext:
                cx = norm(ext[0] + ext[2] / 2.0, screen_w)
                cy = norm(ext[1] + ext[3] / 2.0, screen_h)
                pos = f" @ ({cx}, {cy})"
                if role in interactive_roles and len(som) < 200:
                    som.append({
                        "index": len(som) + 1,
                        "role": role,
                        "name": name,
                        "x": cx,
                        "y": cy,
                        "width": norm(ext[2], screen_w),
                        "height": norm(ext[3], screen_h),
                    })
            lines.append(f"{indent}{role}: {name}{pos}")
        count = min(node.get_child_count(), 64)
        for i in range(count):
            walk(node.get_child_at_index(i), depth + 1)
    except Exception:
        pass

if desktop is not None:
    for i in range(desktop.get_child_count()):
        app = desktop.get_child_at_index(i)
        if app is None:
            continue
        try:
            for j in range(app.get_child_count()):
                win = app.get_child_at_index(j)
                if win is None:
                    continue
                st = win.get_state_set()
                if st and st.contains(Atspi.StateType.ACTIVE):
                    walk(win, 0)
                    break
        except Exception:
            pass
        if lines:
            break

if mode == "som":
    print(json.dumps({"elements": som}))
else:
    print(json.dumps({"tree": "\n".join(lines)}))
`

func (b *LinuxBackend) runATSPIHelper(ctx context.Context, mode string, geo ScreenGeometry) ([]byte, error) {
	r := b.runner()
	wStr := strconv.Itoa(geo.Width)
	hStr := strconv.Itoa(geo.Height)

	if _, err := r.LookPath("uv"); err == nil {
		out, err := r.Run(ctx, "uv", nil, "run", "python", "-c", atspiHelperScript, mode, wStr, hStr)
		if err == nil && len(bytes.TrimSpace(out)) > 0 {
			return out, nil
		}
	}
	if _, err := r.LookPath("python3"); err == nil {
		return r.Run(ctx, "python3", nil, "-c", atspiHelperScript, mode, wStr, hStr)
	}
	return nil, errors.New("neither uv nor python3 found for AT-SPI2 inspection")
}

// ReadScreen reads the focused application's accessibility tree via AT-SPI2.
func (b *LinuxBackend) ReadScreen(ctx context.Context) (string, error) {
	geo, _ := b.ScreenSize(ctx)
	out, err := b.runATSPIHelper(ctx, "screen", geo)
	if err != nil {
		return "", err
	}
	var resp struct {
		Tree  string `json:"tree"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &resp); err != nil {
		return strings.TrimSpace(string(out)), nil
	}
	if resp.Error != "" {
		return "", errors.New(resp.Error)
	}
	return resp.Tree, nil
}

// ReadSOM enumerates interactive UI elements with normalized 0..999 coordinates via AT-SPI2.
func (b *LinuxBackend) ReadSOM(ctx context.Context) ([]SOMElement, error) {
	geo, _ := b.ScreenSize(ctx)
	out, err := b.runATSPIHelper(ctx, "som", geo)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Elements []SOMElement `json:"elements"`
		Error    string       `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &resp); err != nil {
		return nil, fmt.Errorf("parse AT-SPI2 SOM response: %w", err)
	}
	if resp.Error != "" {
		return nil, errors.New(resp.Error)
	}
	return resp.Elements, nil
}

// GetClipboard reads the X11 clipboard using xclip or xsel.
func (b *LinuxBackend) GetClipboard(ctx context.Context) (string, error) {
	r := b.runner()
	if _, err := r.LookPath("xclip"); err == nil {
		out, err := r.Run(ctx, "xclip", nil, "-selection", "clipboard", "-o")
		if err != nil {
			return "", err
		}
		return string(out), nil
	}
	if _, err := r.LookPath("xsel"); err == nil {
		out, err := r.Run(ctx, "xsel", nil, "--clipboard", "--output")
		if err != nil {
			return "", err
		}
		return string(out), nil
	}
	return "", errors.New("no clipboard tool available (tried xclip, xsel)")
}

// SetClipboard writes text to the X11 clipboard using xclip or xsel.
func (b *LinuxBackend) SetClipboard(ctx context.Context, text string) error {
	r := b.runner()
	if _, err := r.LookPath("xclip"); err == nil {
		_, err := r.Run(ctx, "xclip", []byte(text), "-selection", "clipboard", "-i")
		return err
	}
	if _, err := r.LookPath("xsel"); err == nil {
		_, err := r.Run(ctx, "xsel", []byte(text), "--clipboard", "--input")
		return err
	}
	return errors.New("no clipboard tool available (tried xclip, xsel)")
}

// nodeBridgeHarness runs a user CUA async JS snippet inside Node.js with a stdin/stdout
// JSON-RPC bridge calling back into the Go CUA Service (capped at 30 calls / 35s).
const nodeBridgeHarness = `
const readline = require("readline");
const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
let nextId = 1;
const pending = new Map();
let callCount = 0;
const MAX_CALLS = 30;

rl.on("line", (line) => {
  if (!line.trim()) return;
  let msg;
  try { msg = JSON.parse(line); } catch { return; }
  if (msg.id && pending.has(msg.id)) {
    const { resolve, reject } = pending.get(msg.id);
    pending.delete(msg.id);
    if (msg.error) reject(new Error(msg.error));
    else resolve(msg.result);
  }
});

function rpc(op, params) {
  if (++callCount > MAX_CALLS) {
    return Promise.reject(new Error("CUA script exceeded 30-call cap"));
  }
  return new Promise((resolve, reject) => {
    const id = nextId++;
    pending.set(id, { resolve, reject });
    process.stdout.write(JSON.stringify({ type: "rpc", id, op, params: params || {} }) + "\n");
  });
}

function makeElement(el) {
  return {
    ...el,
    click: () => rpc("click", { x: el.x, y: el.y }),
    doubleClick: () => rpc("double_click", { x: el.x, y: el.y }),
    type: async (text, opts) => {
      await rpc("click", { x: el.x, y: el.y });
      return rpc("type", { text, press_enter: Boolean(opts && opts.pressEnter) });
    },
  };
}

function makeApp(name) {
  return {
    name,
    state: () => rpc("read_screen", {}),
    som: () => rpc("read_som", {}),
    findOne: async (label, opts) => {
      const res = await rpc("read_som", {});
      const elems = (res && res.elements) || [];
      const q = String(label || "").toLowerCase();
      const wantRole = opts && opts.role ? String(opts.role).toLowerCase() : "";
      const hit = elems.find((e) => {
        const nameOk = String(e.name || "").toLowerCase().includes(q);
        const roleOk = !wantRole || String(e.role || "").toLowerCase().includes(wantRole);
        return nameOk && roleOk;
      });
      if (!hit) throw new Error("element not found: " + label);
      return makeElement(hit);
    },
    waitFor: async (label, opts) => {
      const timeoutMs = Math.min(Number((opts && opts.timeoutMs) || 5000), 15000);
      const deadline = Date.now() + timeoutMs;
      const q = String(label || "").toLowerCase();
      while (Date.now() <= deadline) {
        const res = await rpc("read_som", {});
        const elems = (res && res.elements) || [];
        const hit = elems.find((e) => String(e.name || "").toLowerCase().includes(q));
        if (hit) return makeElement(hit);
        await rpc("wait", { seconds: 0.1 });
      }
      throw new Error("timed out waiting for element: " + label);
    },
  };
}

const cua = {
  openApp: async (name) => { await rpc("open_app", { AppName: name }); return makeApp(name); },
  click: (x, y) => rpc("click", { x, y }),
  doubleClick: (x, y) => rpc("double_click", { x, y }),
  rightClick: (x, y) => rpc("right_click", { x, y }),
  move: (x, y) => rpc("move", { x, y }),
  dragAndDrop: (sx, sy, ex, ey) => rpc("drag_and_drop", { start_x: sx, start_y: sy, end_x: ex, end_y: ey }),
  scroll: (x, y, direction, clicks) => rpc("scroll", { x, y, direction, magnitude_in_wheel_clicks: clicks || 3 }),
  type: (text, opts) => rpc("type", { text, press_enter: Boolean(opts && opts.pressEnter) }),
  pressKey: (key) => rpc("press_key", { key }),
  hotkey: (keys) => rpc("hotkey", { keys }),
  wait: (seconds) => rpc("wait", { seconds }),
  sleep: (seconds) => rpc("wait", { seconds }),
  screenshot: (savePath) => rpc("take_screenshot", savePath ? { save_path: savePath } : {}),
  readScreen: () => rpc("read_screen", {}),
  readSom: () => rpc("read_som", {}),
  getClipboard: () => rpc("get_clipboard", {}),
  setClipboard: (text) => rpc("set_clipboard", { Text: text }),
};

const userCode = process.env.AGY_CUA_SCRIPT || "";
(async () => {
  try {
    const fn = new Function("cua", "return (async () => {\n" + userCode + "\n})();");
    const val = await fn(cua);
    process.stdout.write(JSON.stringify({ type: "done", value: val === undefined ? null : val }) + "\n");
    process.exit(0);
  } catch (err) {
    process.stdout.write(JSON.stringify({ type: "error", error: String(err && err.message ? err.message : err) }) + "\n");
    process.exit(0);
  }
})();
`

// RunScript executes a CUA JavaScript snippet in a sandboxed child `node` process (35s timeout, 30-call cap),
// routing `cua.*` calls back into the Service's Backend. Falls back to python3 if node is unavailable.
func (b *LinuxBackend) RunScript(ctx context.Context, script string, reset bool, svc *Service) (ScriptResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()

	if nodePath, err := b.runner().LookPath("node"); err == nil {
		return runNodeBridge(ctx, nodePath, script, svc)
	}
	if pyPath, err := b.runner().LookPath("python3"); err == nil {
		out, err := b.runner().Run(ctx, pyPath, nil, "-I", "-c", script)
		if err != nil {
			return ScriptResult{}, err
		}
		return ScriptResult{Value: strings.TrimSpace(string(out)), Stdout: string(out)}, nil
	}
	return ScriptResult{}, errors.New("neither node nor python3 found for run_script")
}

func runNodeBridge(ctx context.Context, nodePath, script string, svc *Service) (ScriptResult, error) {
	cmd := exec.CommandContext(ctx, nodePath, "-e", nodeBridgeHarness)
	// Strip sensitive env vars; pass minimal safe environment + script source.
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"NODE_NO_WARNINGS=1",
		"AGY_CUA_SCRIPT=" + script,
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return ScriptResult{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return ScriptResult{}, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return ScriptResult{}, fmt.Errorf("start node CUA script: %w", err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()

	enc := json.NewEncoder(stdin)
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var result ScriptResult
	var scriptErr error
	gotFinal := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg struct {
			Type   string         `json:"type"`
			ID     int            `json:"id"`
			Op     string         `json:"op"`
			Params map[string]any `json:"params"`
			Value  any            `json:"value"`
			Error  string         `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			result.Stdout += line + "\n"
			continue
		}
		switch msg.Type {
		case "rpc":
			res, err := svc.dispatchBridgeOp(ctx, msg.Op, msg.Params)
			reply := map[string]any{"id": msg.ID}
			if err != nil {
				reply["error"] = err.Error()
			} else {
				reply["result"] = res
			}
			_ = enc.Encode(reply)
		case "done":
			result.Value = msg.Value
			gotFinal = true
		case "error":
			scriptErr = errors.New(msg.Error)
			gotFinal = true
		}
		if gotFinal {
			break
		}
	}
	_, _ = io.Copy(io.Discard, stdout)

	if scriptErr != nil {
		return result, scriptErr
	}
	if err := ctx.Err(); err != nil {
		return result, fmt.Errorf("CUA script timed out: %w", err)
	}
	if !gotFinal && stderr.Len() > 0 {
		return result, fmt.Errorf("CUA script failed: %s", strings.TrimSpace(stderr.String()))
	}
	if uiState, err := svc.backend.ReadScreen(ctx); err == nil {
		result.UIState = uiState
	}
	return result, nil
}
