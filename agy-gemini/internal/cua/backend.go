package cua

import (
	"context"
	"fmt"
	"math"
	"strings"
)

// ScreenGeometry holds pixel dimensions of the active desktop display.
type ScreenGeometry struct {
	Width  int
	Height int
}

// SOMElement represents one Set-of-Marks UI element discovered via accessibility tree.
type SOMElement struct {
	Index  int    `json:"index"`
	Role   string `json:"role"`
	Name   string `json:"name"`
	X      int    `json:"x"`      // normalized 0..999 center X
	Y      int    `json:"y"`      // normalized 0..999 center Y
	Width  int    `json:"width"`  // normalized 0..999 width
	Height int    `json:"height"` // normalized 0..999 height
}

// FormatLine returns the canonical Gemini CUA SoM line format:
// `[<index>] <role>: <name> @ (<x>, <y>)`
func (e SOMElement) FormatLine() string {
	return fmt.Sprintf("[%d] %s: %s @ (%d, %d)", e.Index, e.Role, e.Name, e.X, e.Y)
}

// FormatSOMList renders SOM elements into newline-separated canonical lines.
func FormatSOMList(elems []SOMElement) string {
	if len(elems) == 0 {
		return ""
	}
	lines := make([]string, len(elems))
	for i, e := range elems {
		lines[i] = e.FormatLine()
	}
	return strings.Join(lines, "\n")
}

// CoordToPixel converts normalized 0..999 coordinates to absolute pixel coordinates.
func CoordToPixel(normX, normY int, geo ScreenGeometry) (int, int) {
	if geo.Width <= 0 {
		geo.Width = 1920
	}
	if geo.Height <= 0 {
		geo.Height = 1080
	}
	if normX < 0 {
		normX = 0
	} else if normX > 999 {
		normX = 999
	}
	if normY < 0 {
		normY = 0
	} else if normY > 999 {
		normY = 999
	}
	px := int(math.Round(float64(normX) * float64(geo.Width-1) / 999.0))
	py := int(math.Round(float64(normY) * float64(geo.Height-1) / 999.0))
	return px, py
}

// PixelToCoord converts absolute pixel coordinates to normalized 0..999 coordinates.
func PixelToCoord(px, py int, geo ScreenGeometry) (int, int) {
	if geo.Width <= 1 {
		geo.Width = 1920
	}
	if geo.Height <= 1 {
		geo.Height = 1080
	}
	nx := int(math.Round(float64(px) * 999.0 / float64(geo.Width-1)))
	ny := int(math.Round(float64(py) * 999.0 / float64(geo.Height-1)))
	if nx < 0 {
		nx = 0
	} else if nx > 999 {
		nx = 999
	}
	if ny < 0 {
		ny = 0
	} else if ny > 999 {
		ny = 999
	}
	return nx, ny
}

var keySymAliases = map[string]string{
	"ctrl":          "Control_L",
	"control":       "Control_L",
	"control_l":     "Control_L",
	"control_r":     "Control_R",
	"alt":           "Alt_L",
	"option":        "Alt_L",
	"alt_l":         "Alt_L",
	"alt_r":         "Alt_R",
	"shift":         "Shift_L",
	"shift_l":       "Shift_L",
	"shift_r":       "Shift_R",
	"cmd":           "Super_L",
	"command":       "Super_L",
	"super":         "Super_L",
	"meta":          "Super_L",
	"win":           "Super_L",
	"super_l":       "Super_L",
	"super_r":       "Super_R",
	"enter":         "Return",
	"return":        "Return",
	"esc":           "Escape",
	"escape":        "Escape",
	"backspace":     "BackSpace",
	"bksp":          "BackSpace",
	"tab":           "Tab",
	"space":         "space",
	" ":             "space",
	"del":           "Delete",
	"delete":        "Delete",
	"ins":           "Insert",
	"insert":        "Insert",
	"home":          "Home",
	"end":           "End",
	"pageup":        "Prior",
	"page_up":       "Prior",
	"pgup":          "Prior",
	"prior":         "Prior",
	"pagedown":      "Next",
	"page_down":     "Next",
	"pgdn":          "Next",
	"next":          "Next",
	"up":            "Up",
	"arrowup":       "Up",
	"down":          "Down",
	"arrowdown":     "Down",
	"left":          "Left",
	"arrowleft":     "Left",
	"right":         "Right",
	"arrowright":    "Right",
	"capslock":      "Caps_Lock",
	"caps_lock":     "Caps_Lock",
	"numlock":       "Num_Lock",
	"print":         "Print",
	"printscreen":   "Print",
	"minus":         "minus",
	"-":             "minus",
	"equal":         "equal",
	"=":             "equal",
	"plus":          "plus",
	"+":             "plus",
	"slash":         "slash",
	"/":             "slash",
	"backslash":     "backslash",
	"\\":            "backslash",
	"comma":         "comma",
	",":             "comma",
	"period":        "period",
	".":             "period",
	"semicolon":     "semicolon",
	";":             "semicolon",
	"apostrophe":    "apostrophe",
	"'":             "apostrophe",
	"grave":         "grave",
	"`":             "grave",
	"bracketleft":   "bracketleft",
	"[":             "bracketleft",
	"bracketright":  "bracketright",
	"]":             "bracketright",
}

// NormalizeKeySym maps common cross-platform / Gemini schema key names to canonical X11 KeySyms.
func NormalizeKeySym(key string) string {
	if key == " " {
		return "space"
	}
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if mapped, ok := keySymAliases[lower]; ok {
		return mapped
	}
	// Function keys f1..f24 -> F1..F24
	if len(lower) >= 2 && lower[0] == 'f' {
		allDigits := true
		for i := 1; i < len(lower); i++ {
			if lower[i] < '0' || lower[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			return strings.ToUpper(lower)
		}
	}
	return trimmed
}

// ScriptResult holds the result of executing a run_script call.
type ScriptResult struct {
	Value   any    `json:"result,omitempty"`
	UIState string `json:"ui_state,omitempty"`
	Stdout  string `json:"stdout,omitempty"`
}

// Backend abstracts all OS-level GUI automation primitives so LinuxBackend can be swapped with FakeBackend in tests.
type Backend interface {
	ScreenSize(ctx context.Context) (ScreenGeometry, error)
	Click(ctx context.Context, px, py int, button int, count int) error
	MouseDown(ctx context.Context, px, py int, button int) error
	MouseUp(ctx context.Context, px, py int, button int) error
	Move(ctx context.Context, px, py int) error
	DragAndDrop(ctx context.Context, startX, startY, endX, endY int) error
	Scroll(ctx context.Context, px, py int, direction string, clicks int) error
	Type(ctx context.Context, text string, pressEnter bool) error
	PressKey(ctx context.Context, keySym string) error
	KeyDown(ctx context.Context, keySym string) error
	KeyUp(ctx context.Context, keySym string) error
	Hotkey(ctx context.Context, keySyms []string) error
	Screenshot(ctx context.Context) ([]byte, error)
	OpenApp(ctx context.Context, appName string) (string, error)
	ReadScreen(ctx context.Context) (string, error)
	ReadSOM(ctx context.Context) ([]SOMElement, error)
	GetClipboard(ctx context.Context) (string, error)
	SetClipboard(ctx context.Context, text string) error
	RunScript(ctx context.Context, script string, reset bool, svc *Service) (ScriptResult, error)
}

// CmdRunner abstracts subprocess invocation for testing LinuxBackend offline.
type CmdRunner interface {
	LookPath(file string) (string, error)
	Run(ctx context.Context, name string, stdin []byte, args ...string) ([]byte, error)
	StartDetached(ctx context.Context, name string, args ...string) error
}
