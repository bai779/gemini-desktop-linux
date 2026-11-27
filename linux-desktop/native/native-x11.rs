// SPDX-License-Identifier: MIT
use crate::{AppInfo, Bounds};
use std::{thread, time::Duration};
use x11rb::{
    connection::Connection,
    protocol::{xproto::*, xtest::ConnectionExt as _},
    rust_connection::RustConnection,
    CURRENT_TIME,
};

type XResult<T> = std::result::Result<T, Box<dyn std::error::Error>>;

struct Display {
    conn: RustConnection,
    root: Window,
}

impl Display {
    fn open() -> XResult<Self> {
        let (conn, screen) = x11rb::connect(None)?;
        let root = conn.setup().roots[screen].root;
        Ok(Self { conn, root })
    }

    fn atom(&self, name: &str) -> XResult<Atom> {
        Ok(self.conn.intern_atom(false, name.as_bytes())?.reply()?.atom)
    }

    fn property(&self, window: Window, name: &str) -> XResult<GetPropertyReply> {
        Ok(self
            .conn
            .get_property(false, window, self.atom(name)?, AtomEnum::ANY, 0, 4096)?
            .reply()?)
    }

    fn active(&self) -> XResult<Window> {
        let active = self
            .property(self.root, "_NET_ACTIVE_WINDOW")?
            .value32()
            .and_then(|mut v| v.next());
        let window = match active.filter(|w| *w > 1) {
            Some(window) => window,
            None => self.conn.get_input_focus()?.reply()?.focus,
        };
        if window <= 1 || window == self.root {
            return Err("No active X11 window".into());
        }
        Ok(window)
    }

    fn input_in(&self, target: Window) -> XResult<bool> {
        let mut focus = self.conn.get_input_focus()?.reply()?.focus;
        for _ in 0..32 {
            if focus == target {
                return Ok(true);
            }
            if focus <= 1 || focus == self.root {
                break;
            }
            focus = self.conn.query_tree(focus)?.reply()?.parent;
        }
        Ok(false)
    }
}

fn parse_window_id(raw: &str) -> Option<u32> {
    let s = raw.trim();
    if let Some(hex) = s.strip_prefix("x11:0x") {
        return u32::from_str_radix(hex, 16).ok();
    }
    if let Some(hex) = s.strip_prefix("0x").or_else(|| s.strip_prefix("0X")) {
        return u32::from_str_radix(hex, 16).ok();
    }
    if let Some(rest) = s.strip_prefix("window:") {
        let part = rest.split(':').next()?;
        return part.parse::<u32>().ok();
    }
    s.parse::<u32>().ok()
}

fn crc32(bytes: &[u8]) -> u32 {
    let mut crc = 0xffff_ffffu32;
    for &b in bytes {
        crc ^= b as u32;
        for _ in 0..8 {
            let mask = (crc & 1).wrapping_neg();
            crc = (crc >> 1) ^ (0xedb8_8320 & mask);
        }
    }
    !crc
}

fn adler32(bytes: &[u8]) -> u32 {
    const MOD: u32 = 65521;
    let mut s1 = 1u32;
    let mut s2 = 0u32;
    for &b in bytes {
        s1 = (s1 + b as u32) % MOD;
        s2 = (s2 + s1) % MOD;
    }
    (s2 << 16) | s1
}

fn push_png_chunk(out: &mut Vec<u8>, tag: &[u8; 4], data: &[u8]) {
    out.extend_from_slice(&(data.len() as u32).to_be_bytes());
    out.extend_from_slice(tag);
    out.extend_from_slice(data);
    let mut crc_input = Vec::with_capacity(4 + data.len());
    crc_input.extend_from_slice(tag);
    crc_input.extend_from_slice(data);
    out.extend_from_slice(&crc32(&crc_input).to_be_bytes());
}

fn encode_rgba_png(width: u32, height: u32, rgba: &[u8]) -> Vec<u8> {
    let stride = (width as usize) * 4;
    let mut raw = Vec::with_capacity((stride + 1) * (height as usize));
    for row in 0..(height as usize) {
        raw.push(0); // PNG filter type 0 (None)
        let start = row * stride;
        raw.extend_from_slice(&rgba[start..start + stride]);
    }

    // Wrap raw scanlines in valid zlib stream using uncompressed DEFLATE blocks (RFC 1951).
    let mut zlib = Vec::with_capacity(raw.len() + (raw.len() / 65535 + 1) * 5 + 6);
    zlib.push(0x78); // CMF: deflate, 32K window
    zlib.push(0x01); // FLG: no dict, check bits
    let mut offset = 0usize;
    while offset < raw.len() {
        let len = (raw.len() - offset).min(65535);
        let is_final = offset + len >= raw.len();
        zlib.push(if is_final { 0x01 } else { 0x00 });
        let len16 = len as u16;
        zlib.extend_from_slice(&len16.to_le_bytes());
        zlib.extend_from_slice(&(!len16).to_le_bytes());
        zlib.extend_from_slice(&raw[offset..offset + len]);
        offset += len;
    }
    zlib.extend_from_slice(&adler32(&raw).to_be_bytes());

    let mut png = Vec::with_capacity(zlib.len() + 64);
    png.extend_from_slice(&[137, 80, 78, 71, 13, 10, 26, 10]);
    let mut ihdr = [0u8; 13];
    ihdr[0..4].copy_from_slice(&width.to_be_bytes());
    ihdr[4..8].copy_from_slice(&height.to_be_bytes());
    ihdr[8] = 8; // bit depth
    ihdr[9] = 6; // color type RGBA
    ihdr[10] = 0; // compression
    ihdr[11] = 0; // filter
    ihdr[12] = 0; // interlace
    push_png_chunk(&mut png, b"IHDR", &ihdr);
    push_png_chunk(&mut png, b"IDAT", &zlib);
    push_png_chunk(&mut png, b"IEND", &[]);
    png
}

pub fn capture_window_png(handle: &str) -> Option<Vec<u8>> {
    let window = parse_window_id(handle)?;
    if window <= 1 {
        return None;
    }
    (|| -> XResult<Vec<u8>> {
        let d = Display::open()?;
        let geom = d.conn.get_geometry(window)?.reply()?;
        if geom.width == 0 || geom.height == 0 || geom.width > 8192 || geom.height > 8192 {
            return Err("Invalid window geometry".into());
        }
        let img = d
            .conn
            .get_image(
                ImageFormat::Z_PIXMAP,
                window,
                0,
                0,
                geom.width,
                geom.height,
                u32::MAX,
            )?
            .reply()?;
        if img.depth != 24 && img.depth != 32 {
            return Err("Unsupported X11 pixel depth".into());
        }
        let pixels = (geom.width as usize) * (geom.height as usize);
        if img.data.len() < pixels * 4 {
            return Err("Unexpected X11 image buffer length".into());
        }
        let mut rgba = Vec::with_capacity(pixels * 4);
        for chunk in img.data[..pixels * 4].chunks_exact(4) {
            // Standard X11 little-endian 32-bit ZPixmap layout is BGRX/BGRA.
            rgba.push(chunk[2]);
            rgba.push(chunk[1]);
            rgba.push(chunk[0]);
            rgba.push(if img.depth == 32 { chunk[3] } else { 255 });
        }
        Ok(encode_rgba_png(geom.width as u32, geom.height as u32, &rgba))
    })()
    .ok()
}

pub fn foreground() -> Option<AppInfo> {
    let d = Display::open().ok()?;
    let window = d.active().ok()?;
    let title = d
        .property(window, "_NET_WM_NAME")
        .ok()
        .filter(|p| !p.value.is_empty())
        .or_else(|| d.property(window, "WM_NAME").ok())
        .map(|p| String::from_utf8_lossy(&p.value).into_owned())
        .unwrap_or_default();
    let class = d
        .property(window, "WM_CLASS")
        .ok()
        .and_then(|p| {
            p.value
                .split(|b| *b == 0)
                .filter(|s| !s.is_empty())
                .next_back()
                .map(|s| String::from_utf8_lossy(s).into_owned())
        })
        .unwrap_or_default();
    let pid = d
        .property(window, "_NET_WM_PID")
        .ok()
        .and_then(|p| p.value32().and_then(|mut v| v.next()))
        .unwrap_or_default();
    let process = std::fs::read_to_string(format!("/proc/{pid}/comm"))
        .map(|s| s.trim().to_owned())
        .unwrap_or_else(|_| class.clone());
    let bounds = (|| -> XResult<Bounds> {
        let g = d.conn.get_geometry(window)?.reply()?;
        let p = d
            .conn
            .translate_coordinates(window, d.root, 0, 0)?
            .reply()?;
        Ok(Bounds {
            x: p.dst_x.into(),
            y: p.dst_y.into(),
            width: g.width.into(),
            height: g.height.into(),
        })
    })()
    .unwrap_or_default();
    Some(AppInfo {
        app_name: class,
        process_name: process,
        window_title: title,
        hwnd: format!("x11:{window:#x}"),
        process_id: pid,
        bounds,
    })
}

pub fn focus(handle: &str) -> bool {
    let Some(id) = handle
        .strip_prefix("x11:0x")
        .and_then(|s| u32::from_str_radix(s, 16).ok())
    else {
        return false;
    };
    (|| -> XResult<bool> {
        let d = Display::open()?;
        d.conn.get_window_attributes(id)?.reply()?;
        let message = ClientMessageEvent::new(
            32,
            id,
            d.atom("_NET_ACTIVE_WINDOW")?,
            [1, CURRENT_TIME, 0, 0, 0],
        );
        d.conn
            .send_event(
                false,
                d.root,
                EventMask::SUBSTRUCTURE_REDIRECT | EventMask::SUBSTRUCTURE_NOTIFY,
                message,
            )?
            .check()?;
        // A bare X server has no window manager. This also supports the native smoke test.
        if d.property(d.root, "_NET_SUPPORTING_WM_CHECK")?
            .value
            .is_empty()
        {
            d.conn
                .set_input_focus(InputFocus::PARENT, id, CURRENT_TIME)?
                .check()?;
        }
        d.conn.flush()?;
        for _ in 0..10 {
            if d.input_in(id)? {
                return Ok(true);
            }
            thread::sleep(Duration::from_millis(20));
        }
        Ok(false)
    })()
    .unwrap_or(false)
}

pub struct Paste {
    display: Display,
    control: u8,
    v: u8,
}

impl Paste {
    pub fn new() -> std::result::Result<Self, String> {
        (|| -> XResult<Self> {
            let display = Display::open()?;
            display.active()?;
            display.conn.xtest_get_version(2, 2)?.reply()?;
            let setup = display.conn.setup();
            let first = setup.min_keycode;
            let count = setup.max_keycode - first + 1;
            let mapping = display.conn.get_keyboard_mapping(first, count)?.reply()?;
            let keycode = |symbol| {
                mapping
                    .keysyms
                    .chunks(mapping.keysyms_per_keycode as usize)
                    .position(|row| row.contains(&symbol))
                    .map(|i| first + i as u8)
            };
            let control = keycode(0xffe3).ok_or("Control_L is absent from the keymap")?;
            let v = keycode(0x76).ok_or("V is absent from the keymap")?;
            Ok(Self {
                display,
                control,
                v,
            })
        })()
        .map_err(|e| e.to_string())
    }

    pub fn send(self) -> std::result::Result<(), String> {
        (|| -> XResult<()> {
            let d = &self.display;
            // Do not release a modifier that the user still holds.
            let keys = d.conn.query_keymap()?.reply()?.keys;
            let held = keys[self.control as usize / 8] & (1 << (self.control % 8)) != 0;
            if !held {
                d.conn
                    .xtest_fake_input(KEY_PRESS_EVENT, self.control, CURRENT_TIME, d.root, 0, 0, 0)?
                    .check()?;
            }
            d.conn
                .xtest_fake_input(KEY_PRESS_EVENT, self.v, CURRENT_TIME, d.root, 0, 0, 0)?
                .check()?;
            d.conn
                .xtest_fake_input(KEY_RELEASE_EVENT, self.v, CURRENT_TIME, d.root, 0, 0, 0)?
                .check()?;
            if !held {
                d.conn
                    .xtest_fake_input(
                        KEY_RELEASE_EVENT,
                        self.control,
                        CURRENT_TIME,
                        d.root,
                        0,
                        0,
                        0,
                    )?
                    .check()?;
            }
            d.conn.flush()?;
            Ok(())
        })()
        .map_err(|e| e.to_string())
    }
}
