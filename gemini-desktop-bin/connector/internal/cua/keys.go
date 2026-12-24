package cua

import (
	"fmt"
	"strings"
)

// KeySpec describes a keyboard key across X11 (XKB keysym) and Wayland/evdev backends.
type KeySpec struct {
	Canonical  string
	XKBKeysym  uint32
	EvdevCode  uint16
	IsModifier bool
	NeedsShift bool
	MappedCmd  bool
}

// Linux evdev keycodes (from linux/input-event-codes.h).
const (
	evdevKeyEsc        uint16 = 1
	evdevKey1          uint16 = 2
	evdevKey2          uint16 = 3
	evdevKey3          uint16 = 4
	evdevKey4          uint16 = 5
	evdevKey5          uint16 = 6
	evdevKey6          uint16 = 7
	evdevKey7          uint16 = 8
	evdevKey8          uint16 = 9
	evdevKey9          uint16 = 10
	evdevKey0          uint16 = 11
	evdevKeyMinus      uint16 = 12
	evdevKeyEqual      uint16 = 13
	evdevKeyBackspace  uint16 = 14
	evdevKeyTab        uint16 = 15
	evdevKeyQ          uint16 = 16
	evdevKeyW          uint16 = 17
	evdevKeyE          uint16 = 18
	evdevKeyR          uint16 = 19
	evdevKeyT          uint16 = 20
	evdevKeyY          uint16 = 21
	evdevKeyU          uint16 = 22
	evdevKeyI          uint16 = 23
	evdevKeyO          uint16 = 24
	evdevKeyP          uint16 = 25
	evdevKeyLeftBrace  uint16 = 26
	evdevKeyRightBrace uint16 = 27
	evdevKeyEnter      uint16 = 28
	evdevKeyLeftCtrl   uint16 = 29
	evdevKeyA          uint16 = 30
	evdevKeyS          uint16 = 31
	evdevKeyD          uint16 = 32
	evdevKeyF          uint16 = 33
	evdevKeyG          uint16 = 34
	evdevKeyH          uint16 = 35
	evdevKeyJ          uint16 = 36
	evdevKeyK          uint16 = 37
	evdevKeyL          uint16 = 38
	evdevKeySemicolon  uint16 = 39
	evdevKeyApostrophe uint16 = 40
	evdevKeyGrave      uint16 = 41
	evdevKeyLeftShift  uint16 = 42
	evdevKeyBackslash  uint16 = 43
	evdevKeyZ          uint16 = 44
	evdevKeyX          uint16 = 45
	evdevKeyC          uint16 = 46
	evdevKeyV          uint16 = 47
	evdevKeyB          uint16 = 48
	evdevKeyN          uint16 = 49
	evdevKeyM          uint16 = 50
	evdevKeyComma      uint16 = 51
	evdevKeyDot        uint16 = 52
	evdevKeySlash      uint16 = 53
	evdevKeyRightShift uint16 = 54
	evdevKeyLeftAlt    uint16 = 56
	evdevKeySpace      uint16 = 57
	evdevKeyCapsLock   uint16 = 58
	evdevKeyF1         uint16 = 59
	evdevKeyF2         uint16 = 60
	evdevKeyF3         uint16 = 61
	evdevKeyF4         uint16 = 62
	evdevKeyF5         uint16 = 63
	evdevKeyF6         uint16 = 64
	evdevKeyF7         uint16 = 65
	evdevKeyF8         uint16 = 66
	evdevKeyF9         uint16 = 67
	evdevKeyF10        uint16 = 68
	evdevKeyF11        uint16 = 87
	evdevKeyF12        uint16 = 88
	evdevKeyRightCtrl  uint16 = 97
	evdevKeySysRq      uint16 = 99
	evdevKeyRightAlt   uint16 = 100
	evdevKeyHome       uint16 = 102
	evdevKeyUp         uint16 = 103
	evdevKeyPageUp     uint16 = 104
	evdevKeyLeft       uint16 = 105
	evdevKeyRight      uint16 = 106
	evdevKeyEnd        uint16 = 107
	evdevKeyDown       uint16 = 108
	evdevKeyPageDown   uint16 = 109
	evdevKeyInsert     uint16 = 110
	evdevKeyDelete     uint16 = 111
	evdevKeyPause      uint16 = 119
	evdevKeyLeftMeta   uint16 = 125
	evdevKeyRightMeta  uint16 = 126
	evdevKeyF13        uint16 = 183
	evdevKeyF14        uint16 = 184
	evdevKeyF15        uint16 = 185
	evdevKeyF16        uint16 = 186
	evdevKeyF17        uint16 = 187
	evdevKeyF18        uint16 = 188
	evdevKeyF19        uint16 = 189
	evdevKeyF20        uint16 = 190
	evdevKeyF21        uint16 = 191
	evdevKeyF22        uint16 = 192
	evdevKeyF23        uint16 = 193
	evdevKeyF24        uint16 = 194
)

var keyTable map[string]KeySpec

func init() {
	keyTable = make(map[string]KeySpec, 160)
	add := func(spec KeySpec, aliases ...string) {
		keyTable[spec.Canonical] = spec
		for _, a := range aliases {
			keyTable[a] = spec
		}
	}

	add(KeySpec{Canonical: "return", XKBKeysym: 0xff0d, EvdevCode: evdevKeyEnter}, "enter", "kp_enter")
	add(KeySpec{Canonical: "tab", XKBKeysym: 0xff09, EvdevCode: evdevKeyTab})
	add(KeySpec{Canonical: "backspace", XKBKeysym: 0xff08, EvdevCode: evdevKeyBackspace}, "back_space")
	add(KeySpec{Canonical: "delete", XKBKeysym: 0xffff, EvdevCode: evdevKeyDelete}, "forward_delete", "del")
	add(KeySpec{Canonical: "insert", XKBKeysym: 0xff63, EvdevCode: evdevKeyInsert})
	add(KeySpec{Canonical: "escape", XKBKeysym: 0xff1b, EvdevCode: evdevKeyEsc}, "esc")
	add(KeySpec{Canonical: "space", XKBKeysym: 0x0020, EvdevCode: evdevKeySpace}, " ")
	add(KeySpec{Canonical: "home", XKBKeysym: 0xff50, EvdevCode: evdevKeyHome})
	add(KeySpec{Canonical: "end", XKBKeysym: 0xff57, EvdevCode: evdevKeyEnd})
	add(KeySpec{Canonical: "page_up", XKBKeysym: 0xff55, EvdevCode: evdevKeyPageUp}, "pageup", "prior")
	add(KeySpec{Canonical: "page_down", XKBKeysym: 0xff56, EvdevCode: evdevKeyPageDown}, "pagedown", "next")
	add(KeySpec{Canonical: "left", XKBKeysym: 0xff51, EvdevCode: evdevKeyLeft}, "arrowleft", "arrow_left")
	add(KeySpec{Canonical: "up", XKBKeysym: 0xff52, EvdevCode: evdevKeyUp}, "arrowup", "arrow_up")
	add(KeySpec{Canonical: "right", XKBKeysym: 0xff53, EvdevCode: evdevKeyRight}, "arrowright", "arrow_right")
	add(KeySpec{Canonical: "down", XKBKeysym: 0xff54, EvdevCode: evdevKeyDown}, "arrowdown", "arrow_down")

	add(KeySpec{Canonical: "shift", XKBKeysym: 0xffe1, EvdevCode: evdevKeyLeftShift, IsModifier: true}, "shift_l")
	add(KeySpec{Canonical: "shift_r", XKBKeysym: 0xffe2, EvdevCode: evdevKeyRightShift, IsModifier: true})
	add(KeySpec{Canonical: "ctrl", XKBKeysym: 0xffe3, EvdevCode: evdevKeyLeftCtrl, IsModifier: true}, "control", "control_l")
	add(KeySpec{Canonical: "control_r", XKBKeysym: 0xffe4, EvdevCode: evdevKeyRightCtrl, IsModifier: true}, "ctrl_r")
	add(KeySpec{Canonical: "alt", XKBKeysym: 0xffe9, EvdevCode: evdevKeyLeftAlt, IsModifier: true}, "option", "alt_l", "option_l")
	add(KeySpec{Canonical: "alt_r", XKBKeysym: 0xffea, EvdevCode: evdevKeyRightAlt, IsModifier: true}, "option_r")
	add(KeySpec{Canonical: "meta", XKBKeysym: 0xffeb, EvdevCode: evdevKeyLeftMeta, IsModifier: true}, "meta_l", "super", "super_l", "win", "windows")
	add(KeySpec{Canonical: "super_r", XKBKeysym: 0xffec, EvdevCode: evdevKeyRightMeta, IsModifier: true}, "meta_r", "win_r")

	add(KeySpec{Canonical: "caps_lock", XKBKeysym: 0xffe5, EvdevCode: evdevKeyCapsLock}, "capslock")
	add(KeySpec{Canonical: "pause", XKBKeysym: 0xff13, EvdevCode: evdevKeyPause})
	add(KeySpec{Canonical: "print", XKBKeysym: 0xff61, EvdevCode: evdevKeySysRq}, "printscreen", "print_screen")

	add(KeySpec{Canonical: "comma", XKBKeysym: ',', EvdevCode: evdevKeyComma}, ",")
	add(KeySpec{Canonical: "period", XKBKeysym: '.', EvdevCode: evdevKeyDot}, ".")
	add(KeySpec{Canonical: "minus", XKBKeysym: '-', EvdevCode: evdevKeyMinus}, "-")
	add(KeySpec{Canonical: "equal", XKBKeysym: '=', EvdevCode: evdevKeyEqual}, "equals", "=")
	add(KeySpec{Canonical: "slash", XKBKeysym: '/', EvdevCode: evdevKeySlash}, "/")
	add(KeySpec{Canonical: "backslash", XKBKeysym: '\\', EvdevCode: evdevKeyBackslash}, `\`)
	add(KeySpec{Canonical: "semicolon", XKBKeysym: ';', EvdevCode: evdevKeySemicolon}, ";")
	add(KeySpec{Canonical: "apostrophe", XKBKeysym: '\'', EvdevCode: evdevKeyApostrophe}, "'")
	add(KeySpec{Canonical: "grave", XKBKeysym: '`', EvdevCode: evdevKeyGrave}, "`")
	add(KeySpec{Canonical: "bracketleft", XKBKeysym: '[', EvdevCode: evdevKeyLeftBrace}, "[")
	add(KeySpec{Canonical: "bracketright", XKBKeysym: ']', EvdevCode: evdevKeyRightBrace}, "]")
	add(KeySpec{Canonical: "plus", XKBKeysym: '+', EvdevCode: evdevKeyEqual, NeedsShift: true}, "add", "+")
	add(KeySpec{Canonical: "underscore", XKBKeysym: '_', EvdevCode: evdevKeyMinus, NeedsShift: true}, "_")
	add(KeySpec{Canonical: "colon", XKBKeysym: ':', EvdevCode: evdevKeySemicolon, NeedsShift: true}, ":")
	add(KeySpec{Canonical: "question", XKBKeysym: '?', EvdevCode: evdevKeySlash, NeedsShift: true}, "?")
	add(KeySpec{Canonical: "tilde", XKBKeysym: '~', EvdevCode: evdevKeyGrave, NeedsShift: true}, "~")
	add(KeySpec{Canonical: "exclam", XKBKeysym: '!', EvdevCode: evdevKey1, NeedsShift: true}, "!")
	add(KeySpec{Canonical: "at", XKBKeysym: '@', EvdevCode: evdevKey2, NeedsShift: true}, "@")
	add(KeySpec{Canonical: "kp_add", XKBKeysym: 0xffab, EvdevCode: 78}, "numpad_add")
	add(KeySpec{Canonical: "kp_subtract", XKBKeysym: 0xffad, EvdevCode: 74}, "numpad_subtract")
	add(KeySpec{Canonical: "kp_multiply", XKBKeysym: 0xffaa, EvdevCode: 55}, "numpad_multiply")
	add(KeySpec{Canonical: "kp_divide", XKBKeysym: 0xffaf, EvdevCode: 98}, "numpad_divide")

	letters := map[rune]uint16{
		'a': evdevKeyA, 'b': evdevKeyB, 'c': evdevKeyC, 'd': evdevKeyD, 'e': evdevKeyE,
		'f': evdevKeyF, 'g': evdevKeyG, 'h': evdevKeyH, 'i': evdevKeyI, 'j': evdevKeyJ,
		'k': evdevKeyK, 'l': evdevKeyL, 'm': evdevKeyM, 'n': evdevKeyN, 'o': evdevKeyO,
		'p': evdevKeyP, 'q': evdevKeyQ, 'r': evdevKeyR, 's': evdevKeyS, 't': evdevKeyT,
		'u': evdevKeyU, 'v': evdevKeyV, 'w': evdevKeyW, 'x': evdevKeyX, 'y': evdevKeyY,
		'z': evdevKeyZ,
	}
	for ch, code := range letters {
		s := string(ch)
		keyTable[s] = KeySpec{Canonical: s, XKBKeysym: uint32(ch), EvdevCode: code}
	}

	digits := map[rune]uint16{
		'0': evdevKey0, '1': evdevKey1, '2': evdevKey2, '3': evdevKey3, '4': evdevKey4,
		'5': evdevKey5, '6': evdevKey6, '7': evdevKey7, '8': evdevKey8, '9': evdevKey9,
	}
	for ch, code := range digits {
		s := string(ch)
		keyTable[s] = KeySpec{Canonical: s, XKBKeysym: uint32(ch), EvdevCode: code}
	}

	fkeys := []uint16{
		evdevKeyF1, evdevKeyF2, evdevKeyF3, evdevKeyF4, evdevKeyF5, evdevKeyF6,
		evdevKeyF7, evdevKeyF8, evdevKeyF9, evdevKeyF10, evdevKeyF11, evdevKeyF12,
		evdevKeyF13, evdevKeyF14, evdevKeyF15, evdevKeyF16, evdevKeyF17, evdevKeyF18,
		evdevKeyF19, evdevKeyF20, evdevKeyF21, evdevKeyF22, evdevKeyF23, evdevKeyF24,
	}
	for i, code := range fkeys {
		n := i + 1
		name := fmt.Sprintf("f%d", n)
		keyTable[name] = KeySpec{Canonical: name, XKBKeysym: uint32(0xffbd + n), EvdevCode: code}
	}
}

// LookupKey parses a key name into a KeySpec.
// macOS command keys (cmd/command/cmd_l/cmd_r) are mapped to ctrl with mappedCmd=true.
func LookupKey(raw string) (KeySpec, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return KeySpec{}, false, &PolicyError{Code: ErrCodeInvalidParams, Message: "empty key name"}
	}
	lower := strings.ToLower(trimmed)
	switch lower {
	case "cmd", "command", "cmd_l", "cmd_r":
		spec := keyTable["ctrl"]
		spec.MappedCmd = true
		return spec, true, nil
	}
	if spec, ok := keyTable[lower]; ok {
		return spec, false, nil
	}
	// Single printable character fallback for punctuation/Unicode keys.
	runes := []rune(trimmed)
	if len(runes) == 1 && runes[0] >= 0x20 && runes[0] != 0x7f {
		r := runes[0]
		sym := RuneToXKBKeysym(r)
		if r >= 'A' && r <= 'Z' {
			if spec, ok := keyTable[string(r+('a'-'A'))]; ok {
				return spec, false, nil
			}
		}
		evdevCode, needsShift, _ := usASCIIEvdev(r)
		return KeySpec{
			Canonical:  strings.ToLower(string(r)),
			XKBKeysym:  sym,
			EvdevCode:  evdevCode,
			NeedsShift: needsShift,
		}, false, nil
	}
	return KeySpec{}, false, &PolicyError{Code: ErrCodeInvalidParams, Message: fmt.Sprintf("unsupported key name %q", raw)}
}

// ParseKeyList parses a list of key names into KeySpecs.
func ParseKeyList(names []string) ([]KeySpec, bool, error) {
	if len(names) == 0 {
		return nil, false, &PolicyError{Code: ErrCodeInvalidParams, Message: "missing required key list"}
	}
	out := make([]KeySpec, 0, len(names))
	mappedCmd := false
	for _, name := range names {
		spec, mc, err := LookupKey(name)
		if err != nil {
			return nil, false, err
		}
		if mc {
			mappedCmd = true
		}
		out = append(out, spec)
	}
	return out, mappedCmd, nil
}

// RuneToXKBKeysym converts a Unicode rune into its XKB keysym.
func RuneToXKBKeysym(r rune) uint32 {
	switch r {
	case '\n', '\r':
		return 0xff0d // Return
	case '\t':
		return 0xff09 // Tab
	case '\b':
		return 0xff08 // BackSpace
	}
	if r >= 0x20 && r <= 0x7e {
		return uint32(r)
	}
	if r >= 0x00a0 && r <= 0x00ff {
		return uint32(r)
	}
	if r >= 0x0100 && r <= 0x10ffff {
		return 0x01000000 | uint32(r)
	}
	return 0
}

// IsModifierKey reports whether spec is a modifier key.
func (k KeySpec) IsModifierKey() bool {
	return k.IsModifier
}

// KeyToken returns a stable identifier for held-key tracking.
func (k KeySpec) KeyToken() string {
	if k.Canonical != "" {
		return k.Canonical
	}
	return fmt.Sprintf("sym:%#x", k.XKBKeysym)
}
