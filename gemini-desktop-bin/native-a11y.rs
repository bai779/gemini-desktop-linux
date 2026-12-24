// SPDX-License-Identifier: MIT
// AT-SPI calls remain on the calling thread. Each scan has a time and node limit.
use crate::{A11yElement, AppInfo, Bounds};
use std::{
    collections::VecDeque,
    ffi::{c_char, c_int, c_uint, c_void, CStr, CString},
    ptr,
    sync::{Mutex, OnceLock},
    time::{Duration, Instant},
};

type Ptr = *mut c_void;
type ErrorOut = *mut Ptr;
const ACTIVE: c_int = 1;
const DEFUNCT: c_int = 6;
const EDITABLE: c_int = 7;
const FOCUSED: c_int = 12;
const SHOWING: c_int = 25;
const READ_ONLY: c_int = 43;

const MAX_CHILDREN_PER_NODE: i32 = 256;
const ACTIVE_FRAME_TIMEOUT: Duration = Duration::from_millis(500);
const ELEMENTS_MAX_NODES: usize = 256;
const ELEMENTS_MAX_RESULTS: usize = 128;
const ELEMENTS_MAX_DEPTH: usize = 24;
const ELEMENTS_TIMEOUT: Duration = Duration::from_millis(350);
const FOCUS_MAX_NODES: usize = 2048;
const FOCUS_MAX_DEPTH: usize = 48;
const FOCUS_TIMEOUT: Duration = Duration::from_millis(500);
const SUBTREE_REFINE_MAX_NODES: usize = 128;

static LOCK: Mutex<()> = Mutex::new(());

#[derive(Clone, Copy, Default, Debug, PartialEq, Eq)]
struct NodeStates {
    active: bool,
    defunct: bool,
    editable: bool,
    focused: bool,
    showing: bool,
    read_only: bool,
}

#[derive(Clone, Copy, Debug)]
struct ScanLimits {
    max_nodes: usize,
    max_depth: usize,
    timeout: Duration,
}

#[derive(Debug, PartialEq, Eq)]
enum FocusMatch<T> {
    None,
    Fallback(T),
    Exact(T),
}

trait A11yNode: Sized {
    fn states(&self) -> NodeStates;
    fn child_count(&self) -> i32;
    fn child(&self, index: i32) -> Option<Self>;
}

trait EditableCandidate: A11yNode {
    type Text;
    type Edit;
    fn role(&self) -> String;
    fn text_iface(&self) -> Option<Self::Text>;
    fn editable_text_iface(&self) -> Option<Self::Edit>;
    fn caret_offset(text: &Self::Text) -> i32;
}

fn is_password_role(role: &str) -> bool {
    role.to_ascii_lowercase().contains("password")
}

fn classify_editable_target(
    states: NodeStates,
    role: &str,
    has_text: bool,
    has_editable_text: bool,
    caret_offset: i32,
) -> FocusMatch<()> {
    if !states.focused
        || states.defunct
        || states.read_only
        || !has_editable_text
        || !has_text
        || caret_offset < 0
        || is_password_role(role)
    {
        return FocusMatch::None;
    }
    if states.editable {
        FocusMatch::Exact(())
    } else {
        FocusMatch::Fallback(())
    }
}

fn focus_limits() -> ScanLimits {
    ScanLimits {
        max_nodes: FOCUS_MAX_NODES,
        max_depth: FOCUS_MAX_DEPTH,
        timeout: FOCUS_TIMEOUT,
    }
}

#[repr(C)]
struct Rect {
    x: i32,
    y: i32,
    width: i32,
    height: i32,
}
#[repr(C)]
struct Range {
    start: i32,
    end: i32,
}

unsafe extern "C" {
    fn atspi_init() -> c_int;
    fn atspi_set_timeout(timeout: c_int, startup: c_int);
    fn atspi_get_desktop(index: c_int) -> Ptr;
    fn atspi_accessible_clear_cache_single(object: Ptr);
    fn atspi_accessible_get_child_count(object: Ptr, error: ErrorOut) -> c_int;
    fn atspi_accessible_get_child_at_index(object: Ptr, index: c_int, error: ErrorOut) -> Ptr;
    fn atspi_accessible_get_name(object: Ptr, error: ErrorOut) -> *mut c_char;
    fn atspi_accessible_get_role_name(object: Ptr, error: ErrorOut) -> *mut c_char;
    fn atspi_accessible_get_state_set(object: Ptr) -> Ptr;
    fn atspi_accessible_get_process_id(object: Ptr, error: ErrorOut) -> c_uint;
    fn atspi_accessible_get_component_iface(object: Ptr) -> Ptr;
    fn atspi_accessible_get_text_iface(object: Ptr) -> Ptr;
    fn atspi_accessible_get_editable_text_iface(object: Ptr) -> Ptr;
    fn atspi_state_set_contains(object: Ptr, state: c_int) -> c_int;
    fn atspi_component_get_extents(object: Ptr, coord: c_int, error: ErrorOut) -> *mut Rect;
    fn atspi_component_grab_focus(object: Ptr, error: ErrorOut) -> c_int;
    fn atspi_text_get_caret_offset(object: Ptr, error: ErrorOut) -> c_int;
    fn atspi_text_set_caret_offset(object: Ptr, offset: c_int, error: ErrorOut) -> c_int;
    fn atspi_text_get_character_extents(
        object: Ptr,
        offset: c_int,
        coord: c_int,
        error: ErrorOut,
    ) -> *mut Rect;
    fn atspi_text_get_text(object: Ptr, start: c_int, end: c_int, error: ErrorOut) -> *mut c_char;
    fn atspi_text_get_n_selections(object: Ptr, error: ErrorOut) -> c_int;
    fn atspi_text_get_selection(object: Ptr, index: c_int, error: ErrorOut) -> *mut Range;
    fn atspi_editable_text_delete_text(
        object: Ptr,
        start: c_int,
        end: c_int,
        error: ErrorOut,
    ) -> c_int;
    fn atspi_editable_text_insert_text(
        object: Ptr,
        position: c_int,
        text: *const c_char,
        length: c_int,
        error: ErrorOut,
    ) -> c_int;
    fn g_object_unref(object: Ptr);
    fn g_free(memory: Ptr);
}

struct Object(Ptr);
impl Drop for Object {
    fn drop(&mut self) {
        unsafe { g_object_unref(self.0) }
    }
}
impl Object {
    // Every pointer accepted here is an owned GObject reference from libatspi.
    fn owned(pointer: Ptr) -> Option<Self> {
        if pointer.is_null() {
            None
        } else {
            Some(Self(pointer))
        }
    }
    fn accessible(pointer: Ptr) -> Option<Self> {
        let object = Self::owned(pointer)?;
        unsafe {
            // Keep the default cache mask. Disabling it can cause a recursive
            // GetState call while libatspi handles the initial GetItems reply.
            // Invalidate this object so each scan reads current properties.
            atspi_accessible_clear_cache_single(object.0);
        }
        Some(object)
    }
    fn count(&self) -> i32 {
        unsafe {
            atspi_accessible_get_child_count(self.0, ptr::null_mut())
                .clamp(0, MAX_CHILDREN_PER_NODE)
        }
    }
    fn child(&self, index: i32) -> Option<Self> {
        Self::accessible(unsafe {
            atspi_accessible_get_child_at_index(self.0, index, ptr::null_mut())
        })
    }
    fn states(&self) -> NodeStates {
        Self::owned(unsafe { atspi_accessible_get_state_set(self.0) })
            .map(|set| unsafe {
                NodeStates {
                    active: atspi_state_set_contains(set.0, ACTIVE) != 0,
                    defunct: atspi_state_set_contains(set.0, DEFUNCT) != 0,
                    editable: atspi_state_set_contains(set.0, EDITABLE) != 0,
                    focused: atspi_state_set_contains(set.0, FOCUSED) != 0,
                    showing: atspi_state_set_contains(set.0, SHOWING) != 0,
                    read_only: atspi_state_set_contains(set.0, READ_ONLY) != 0,
                }
            })
            .unwrap_or_default()
    }
    fn name(&self) -> String {
        owned_string(unsafe { atspi_accessible_get_name(self.0, ptr::null_mut()) })
    }
    fn role(&self) -> String {
        owned_string(unsafe { atspi_accessible_get_role_name(self.0, ptr::null_mut()) })
    }
    fn text_iface(&self) -> Option<Self> {
        Self::owned(unsafe { atspi_accessible_get_text_iface(self.0) })
    }
    fn editable_text_iface(&self) -> Option<Self> {
        Self::owned(unsafe { atspi_accessible_get_editable_text_iface(self.0) })
    }
    fn bounds(&self) -> Bounds {
        Self::owned(unsafe { atspi_accessible_get_component_iface(self.0) })
            .and_then(|c| {
                owned_rect(unsafe { atspi_component_get_extents(c.0, 0, ptr::null_mut()) })
            })
            .unwrap_or_default()
    }
}

impl A11yNode for Object {
    fn states(&self) -> NodeStates {
        Object::states(self)
    }
    fn child_count(&self) -> i32 {
        Object::count(self)
    }
    fn child(&self, index: i32) -> Option<Self> {
        Object::child(self, index)
    }
}

impl EditableCandidate for Object {
    type Text = Object;
    type Edit = Object;

    fn role(&self) -> String {
        Object::role(self)
    }
    fn text_iface(&self) -> Option<Self::Text> {
        Object::text_iface(self)
    }
    fn editable_text_iface(&self) -> Option<Self::Edit> {
        Object::editable_text_iface(self)
    }
    fn caret_offset(text: &Self::Text) -> i32 {
        unsafe { atspi_text_get_caret_offset(text.0, ptr::null_mut()) }
    }
}

fn owned_string(pointer: *mut c_char) -> String {
    if pointer.is_null() {
        return String::new();
    }
    // libatspi returns a NUL-terminated, GLib-allocated UTF-8 string.
    unsafe {
        let text = CStr::from_ptr(pointer)
            .to_string_lossy()
            .chars()
            .take(4096)
            .collect();
        g_free(pointer.cast());
        text
    }
}
fn owned_rect(pointer: *mut Rect) -> Option<Bounds> {
    if pointer.is_null() {
        return None;
    }
    unsafe {
        let r = &*pointer;
        let result = Bounds {
            x: r.x,
            y: r.y,
            width: r.width,
            height: r.height,
        };
        g_free(pointer.cast());
        Some(result)
    }
}
fn desktop() -> Option<Object> {
    static INITIALIZED: OnceLock<bool> = OnceLock::new();
    if !*INITIALIZED.get_or_init(|| unsafe {
        atspi_set_timeout(100, 500);
        matches!(atspi_init(), 0 | 1)
    }) {
        return None;
    }
    Object::accessible(unsafe { atspi_get_desktop(0) })
}

fn active_frame() -> Option<(Object, String, u32, i32)> {
    let root = desktop()?;
    let deadline = Instant::now() + ACTIVE_FRAME_TIMEOUT;
    for app_index in 0..root.count() {
        if Instant::now() >= deadline {
            break;
        }
        let Some(app) = root.child(app_index) else {
            continue;
        };
        for frame_index in 0..app.count() {
            if Instant::now() >= deadline {
                return None;
            }
            let Some(frame) = app.child(frame_index) else {
                continue;
            };
            let states = frame.states();
            if states.active && !states.defunct {
                let pid = unsafe { atspi_accessible_get_process_id(app.0, ptr::null_mut()) };
                return Some((frame, app.name(), pid, frame_index));
            }
        }
    }
    None
}

fn find_focused<N, T>(
    root: N,
    limits: ScanLimits,
    mut evaluate: impl FnMut(&N, NodeStates) -> FocusMatch<T>,
) -> Option<T>
where
    N: A11yNode,
{
    let deadline = Instant::now() + limits.timeout;
    let root_states = root.states();
    let mut queue = VecDeque::from([(root, 0usize, root_states)]);
    let mut visited = 0usize;
    let mut effective_max_nodes = limits.max_nodes;
    let mut best_exact: Option<T> = None;
    let mut best_fallback: Option<(T, usize)> = None;

    while let Some((node, depth, states)) = queue.pop_front() {
        if visited >= effective_max_nodes || Instant::now() >= deadline {
            break;
        }
        visited += 1;
        if states.defunct {
            continue;
        }

        let mut cached_child_count: Option<i32> = None;
        if states.focused {
            match evaluate(&node, states) {
                FocusMatch::Exact(found) => {
                    let count = if depth < limits.max_depth {
                        let c = node.child_count().clamp(0, MAX_CHILDREN_PER_NODE);
                        cached_child_count = Some(c);
                        c
                    } else {
                        0
                    };
                    if count == 0 {
                        return Some(found);
                    }
                    // Refine within this focused container's subtree in case a deeper
                    // focused target exists, while bounding the extra traversal.
                    best_exact = Some(found);
                    effective_max_nodes = limits
                        .max_nodes
                        .min(visited.saturating_add(SUBTREE_REFINE_MAX_NODES));
                    queue.clear();
                }
                FocusMatch::Fallback(found) if best_exact.is_none() => {
                    if best_fallback
                        .as_ref()
                        .is_none_or(|(_, best_depth)| depth > *best_depth)
                    {
                        best_fallback = Some((found, depth));
                    }
                }
                FocusMatch::Fallback(_) | FocusMatch::None => {}
            }
        }

        if depth < limits.max_depth {
            let count = cached_child_count
                .unwrap_or_else(|| node.child_count().clamp(0, MAX_CHILDREN_PER_NODE));
            for index in 0..count {
                if visited + queue.len() >= effective_max_nodes || Instant::now() >= deadline {
                    break;
                }
                let Some(child) = node.child(index) else {
                    continue;
                };
                let child_states = child.states();
                if !child_states.defunct && (child_states.showing || child_states.focused) {
                    queue.push_back((child, depth + 1, child_states));
                }
            }
        }
    }

    best_exact.or_else(|| best_fallback.map(|(found, _)| found))
}

fn find_focused_editable<N>(root: N, limits: ScanLimits) -> Option<(N::Text, N::Edit, i32)>
where
    N: EditableCandidate,
{
    find_focused(root, limits, |node, states| {
        if states.read_only {
            return FocusMatch::None;
        }
        let Some(edit) = node.editable_text_iface() else {
            return FocusMatch::None;
        };
        let role = node.role();
        if is_password_role(&role) {
            return FocusMatch::None;
        }
        let Some(text) = node.text_iface() else {
            return FocusMatch::None;
        };
        let position = N::caret_offset(&text);
        match classify_editable_target(states, &role, true, true, position) {
            FocusMatch::Exact(()) => FocusMatch::Exact((text, edit, position)),
            FocusMatch::Fallback(()) => FocusMatch::Fallback((text, edit, position)),
            FocusMatch::None => FocusMatch::None,
        }
    })
}

fn collect_nodes<N>(root: N, limits: ScanLimits, max_results: usize) -> Vec<N>
where
    N: A11yNode,
{
    let deadline = Instant::now() + limits.timeout;
    let root_states = root.states();
    let mut queue = VecDeque::from([(root, 0usize, root_states)]);
    let mut result = Vec::with_capacity(max_results.min(limits.max_nodes));
    let mut visited = 0usize;

    while let Some((node, depth, states)) = queue.pop_front() {
        if visited >= limits.max_nodes
            || result.len() >= max_results
            || Instant::now() >= deadline
        {
            break;
        }
        visited += 1;
        if states.defunct {
            continue;
        }

        if depth < limits.max_depth && result.len() + 1 < max_results {
            let count = node.child_count().clamp(0, MAX_CHILDREN_PER_NODE);
            for index in 0..count {
                if visited + queue.len() >= limits.max_nodes
                    || result.len() + 1 + queue.len() >= max_results
                    || Instant::now() >= deadline
                {
                    break;
                }
                let Some(child) = node.child(index) else {
                    continue;
                };
                let child_states = child.states();
                if !child_states.defunct && child_states.showing {
                    queue.push_back((child, depth + 1, child_states));
                }
            }
        }
        result.push(node);
    }
    result
}

pub fn foreground() -> Option<AppInfo> {
    let _guard = LOCK.lock().ok()?;
    let (frame, app_name, pid, index) = active_frame()?;
    let process_name = std::fs::read_to_string(format!("/proc/{pid}/comm"))
        .map(|s| s.trim().to_owned())
        .unwrap_or_else(|_| app_name.clone());
    Some(AppInfo {
        app_name,
        process_name,
        window_title: frame.name(),
        hwnd: format!("atspi:{pid}:{index}"),
        process_id: pid,
        bounds: frame.bounds(),
    })
}
pub fn caret() -> Option<Bounds> {
    let _guard = LOCK.lock().ok()?;
    let (frame, _, _, _) = active_frame()?;
    find_focused(frame, focus_limits(), |node, states| {
        let Some(text) = node.text_iface() else {
            return FocusMatch::None;
        };
        if is_password_role(&node.role()) {
            return FocusMatch::None;
        }
        let offset = unsafe { atspi_text_get_caret_offset(text.0, ptr::null_mut()) };
        if offset < 0 {
            return FocusMatch::None;
        }
        let Some(rect) = owned_rect(unsafe {
            atspi_text_get_character_extents(text.0, offset, 0, ptr::null_mut())
        })
        .filter(|r| r.height > 0) else {
            return FocusMatch::None;
        };
        if states.editable {
            FocusMatch::Exact(rect)
        } else {
            FocusMatch::Fallback(rect)
        }
    })
}
fn selection_range(text: &Object) -> Option<(i32, i32)> {
    unsafe {
        if atspi_text_get_n_selections(text.0, ptr::null_mut()) <= 0 {
            return None;
        }
        let range = atspi_text_get_selection(text.0, 0, ptr::null_mut());
        if range.is_null() {
            return None;
        }
        let result = ((*range).start, (*range).end);
        g_free(range.cast());
        (result.0 >= 0 && result.1 > result.0).then_some(result)
    }
}
pub fn selection() -> Option<String> {
    let _guard = LOCK.lock().ok()?;
    let (frame, _, _, _) = active_frame()?;
    let (text, start, end) = find_focused(frame, focus_limits(), |node, _| {
        let Some(text) = node.text_iface() else {
            return FocusMatch::None;
        };
        if is_password_role(&node.role()) {
            return FocusMatch::None;
        }
        let Some((start, end)) = selection_range(&text) else {
            return FocusMatch::None;
        };
        FocusMatch::Exact((text, start, end))
    })?;
    Some(owned_string(unsafe {
        atspi_text_get_text(text.0, start, end.min(start + 4096), ptr::null_mut())
    }))
}
pub fn elements() -> Vec<A11yElement> {
    let Ok(_guard) = LOCK.lock() else {
        return Vec::new();
    };
    let Some((frame, _, _, _)) = active_frame() else {
        return Vec::new();
    };
    collect_nodes(
        frame,
        ScanLimits {
            max_nodes: ELEMENTS_MAX_NODES,
            max_depth: ELEMENTS_MAX_DEPTH,
            timeout: ELEMENTS_TIMEOUT,
        },
        ELEMENTS_MAX_RESULTS,
    )
    .into_iter()
    .map(|node| {
        let role = node.role();
        let value = if is_password_role(&role) {
            String::new()
        } else {
            node.text_iface()
                .map(|text| {
                    owned_string(unsafe { atspi_text_get_text(text.0, 0, 1024, ptr::null_mut()) })
                })
                .unwrap_or_default()
        };
        A11yElement {
            role,
            name: node.name(),
            automation_id: String::new(),
            value,
            bounds: node.bounds(),
        }
    })
    .collect()
}
pub fn focus(handle: &str) -> bool {
    let Ok(_guard) = LOCK.lock() else {
        return false;
    };
    let parts: Vec<_> = handle.split(':').collect();
    if parts.len() != 3 {
        return false;
    }
    let (Ok(pid), Ok(index)) = (parts[1].parse::<u32>(), parts[2].parse::<i32>()) else {
        return false;
    };
    if index < 0 {
        return false;
    }
    let Some(root) = desktop() else {
        return false;
    };
    for i in 0..root.count() {
        let Some(app) = root.child(i) else {
            continue;
        };
        if unsafe { atspi_accessible_get_process_id(app.0, ptr::null_mut()) } != pid {
            continue;
        }
        let Some(frame) = app.child(index) else {
            return false;
        };
        if frame.states().active {
            return true;
        }
        return Object::owned(unsafe { atspi_accessible_get_component_iface(frame.0) })
            .is_some_and(|c| unsafe { atspi_component_grab_focus(c.0, ptr::null_mut()) != 0 });
    }
    false
}
pub fn insert(value: &str) -> bool {
    let Ok(value_c) = CString::new(value) else {
        return false;
    };
    let Ok(value_len) = i32::try_from(value.len()) else {
        return false;
    };
    let Ok(_guard) = LOCK.lock() else {
        return false;
    };
    let Some((frame, _, _, _)) = active_frame() else {
        return false;
    };
    let Some((text, edit, mut position)) = find_focused_editable(frame, focus_limits()) else {
        return false;
    };
    if let Some((start, end)) = selection_range(&text) {
        if unsafe { atspi_editable_text_delete_text(edit.0, start, end, ptr::null_mut()) } == 0 {
            return false;
        }
        position = start;
    }
    let inserted = unsafe {
        atspi_editable_text_insert_text(
            edit.0,
            position,
            value_c.as_ptr(),
            value_len,
            ptr::null_mut(),
        ) != 0
    };
    if inserted
        && let Ok(char_len) = i32::try_from(value.chars().count())
        && let Some(next_pos) = position.checked_add(char_len)
    {
        unsafe {
            atspi_text_set_caret_offset(text.0, next_pos, ptr::null_mut());
        }
    }
    inserted
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::cell::Cell;
    use std::rc::Rc;

    #[derive(Clone)]
    struct MockNode {
        id: &'static str,
        role: &'static str,
        states: NodeStates,
        has_text: bool,
        has_editable_text: bool,
        caret: i32,
        children: Vec<MockNode>,
        text_reads: Rc<Cell<usize>>,
    }

    impl MockNode {
        fn new(id: &'static str, role: &'static str) -> Self {
            Self {
                id,
                role,
                states: NodeStates {
                    showing: true,
                    ..NodeStates::default()
                },
                has_text: false,
                has_editable_text: false,
                caret: 0,
                children: Vec::new(),
                text_reads: Rc::new(Cell::new(0)),
            }
        }

        fn hidden(mut self) -> Self {
            self.states.showing = false;
            self
        }

        fn focused(mut self) -> Self {
            self.states.focused = true;
            self
        }

        fn editable_state(mut self) -> Self {
            self.states.editable = true;
            self
        }

        fn read_only(mut self) -> Self {
            self.states.read_only = true;
            self
        }

        fn defunct(mut self) -> Self {
            self.states.defunct = true;
            self
        }

        fn with_text(mut self, caret: i32) -> Self {
            self.has_text = true;
            self.caret = caret;
            self
        }

        fn with_editable_text(mut self, caret: i32) -> Self {
            self.has_text = true;
            self.has_editable_text = true;
            self.caret = caret;
            self
        }

        fn with_children(mut self, children: Vec<MockNode>) -> Self {
            self.children = children;
            self
        }
    }

    impl A11yNode for MockNode {
        fn states(&self) -> NodeStates {
            self.states
        }
        fn child_count(&self) -> i32 {
            self.children.len() as i32
        }
        fn child(&self, index: i32) -> Option<Self> {
            usize::try_from(index)
                .ok()
                .and_then(|idx| self.children.get(idx).cloned())
        }
    }

    impl EditableCandidate for MockNode {
        type Text = (&'static str, i32);
        type Edit = &'static str;

        fn role(&self) -> String {
            self.role.to_string()
        }
        fn text_iface(&self) -> Option<Self::Text> {
            self.text_reads.set(self.text_reads.get() + 1);
            self.has_text.then_some((self.id, self.caret))
        }
        fn editable_text_iface(&self) -> Option<Self::Edit> {
            self.has_editable_text.then_some(self.id)
        }
        fn caret_offset(text: &Self::Text) -> i32 {
            text.1
        }
    }

    #[test]
    fn password_role_detection_is_case_insensitive() {
        assert!(is_password_role("password text"));
        assert!(is_password_role("Password Text"));
        assert!(is_password_role("PASSWORD"));
        assert!(!is_password_role("text"));
        assert!(!is_password_role("entry"));
    }

    #[test]
    fn classify_editable_target_checks_all_constraints() {
        let base = NodeStates {
            focused: true,
            editable: true,
            showing: true,
            ..NodeStates::default()
        };
        assert_eq!(
            classify_editable_target(base, "text", true, true, 0),
            FocusMatch::Exact(())
        );
        assert_eq!(
            classify_editable_target(
                NodeStates {
                    editable: false,
                    ..base
                },
                "text",
                true,
                true,
                0
            ),
            FocusMatch::Fallback(())
        );
        assert_eq!(
            classify_editable_target(base, "password text", true, true, 0),
            FocusMatch::None
        );
        assert_eq!(
            classify_editable_target(
                NodeStates {
                    read_only: true,
                    ..base
                },
                "text",
                true,
                true,
                0
            ),
            FocusMatch::None
        );
        assert_eq!(
            classify_editable_target(
                NodeStates {
                    defunct: true,
                    ..base
                },
                "text",
                true,
                true,
                0
            ),
            FocusMatch::None
        );
        assert_eq!(
            classify_editable_target(base, "text", true, false, 0),
            FocusMatch::None
        );
        assert_eq!(
            classify_editable_target(base, "text", false, true, 0),
            FocusMatch::None
        );
        assert_eq!(
            classify_editable_target(base, "text", true, true, -1),
            FocusMatch::None
        );
    }

    #[test]
    fn kate_skips_non_editable_focused_nodes_and_finds_editor() {
        // Reproduces Qt6/KDE Plasma Kate where sidebar list items and page tabs
        // carry FOCUSED before the actual KTextEditor view in BFS order.
        let tree = MockNode::new("frame", "frame").with_children(vec![
            MockNode::new("sidebar", "panel").with_children(vec![
                MockNode::new("doc-list-item", "list item")
                    .focused()
                    .with_text(0),
            ]),
            MockNode::new("tab-bar", "page tab list")
                .with_children(vec![MockNode::new("active-tab", "page tab").focused()]),
            MockNode::new("editor-pane", "panel").with_children(vec![
                MockNode::new("kate-view", "text")
                    .focused()
                    .editable_state()
                    .with_editable_text(17),
            ]),
        ]);

        let found = find_focused_editable(tree, focus_limits());
        assert_eq!(found, Some((("kate-view", 17), "kate-view", 17)));
    }

    #[test]
    fn finds_focused_editable_descendant_inside_focused_container() {
        let non_editable_container = MockNode::new("frame", "frame").with_children(vec![
            MockNode::new("doc-web", "document web")
                .focused()
                .with_text(0)
                .with_children(vec![
                    MockNode::new("wrapper", "section").with_children(vec![
                        MockNode::new("textarea", "entry")
                            .focused()
                            .editable_state()
                            .with_editable_text(4),
                    ]),
                ]),
        ]);
        assert_eq!(
            find_focused_editable(non_editable_container, focus_limits()),
            Some((("textarea", 4), "textarea", 4))
        );

        let editable_container = MockNode::new("frame", "frame").with_children(vec![
            MockNode::new("outer-editor", "document frame")
                .focused()
                .editable_state()
                .with_editable_text(0)
                .with_children(vec![
                    MockNode::new("inner-editor", "text")
                        .focused()
                        .editable_state()
                        .with_editable_text(9),
                ]),
        ]);
        assert_eq!(
            find_focused_editable(editable_container, focus_limits()),
            Some((("inner-editor", 9), "inner-editor", 9))
        );

        let contenteditable_with_plain_children =
            MockNode::new("frame", "frame").with_children(vec![
                MockNode::new("rich-box", "section")
                    .focused()
                    .editable_state()
                    .with_editable_text(3)
                    .with_children(vec![
                        MockNode::new("p1", "paragraph").with_text(0),
                        MockNode::new("p2", "paragraph").with_text(0),
                    ]),
            ]);
        assert_eq!(
            find_focused_editable(contenteditable_with_plain_children, focus_limits()),
            Some((("rich-box", 3), "rich-box", 3))
        );
    }

    #[test]
    fn rejects_focused_password_fields_without_reading_text_iface() {
        let password = MockNode::new("pwd", "password text")
            .focused()
            .editable_state()
            .with_editable_text(2);
        let text_reads = Rc::clone(&password.text_reads);
        let tree = MockNode::new("frame", "frame").with_children(vec![password]);

        assert_eq!(find_focused_editable(tree, focus_limits()), None);
        assert_eq!(text_reads.get(), 0);
    }

    #[test]
    fn prefers_editable_state_over_fallback_and_skips_read_only_and_invalid_caret() {
        let tree = MockNode::new("frame", "frame").with_children(vec![
            MockNode::new("readonly-box", "text")
                .focused()
                .read_only()
                .with_editable_text(0),
            MockNode::new("no-caret-box", "text")
                .focused()
                .editable_state()
                .with_editable_text(-1),
            MockNode::new("fallback-box", "text")
                .focused()
                .with_editable_text(1),
            MockNode::new("real-editor", "text")
                .focused()
                .editable_state()
                .with_editable_text(5),
        ]);
        assert_eq!(
            find_focused_editable(tree, focus_limits()),
            Some((("real-editor", 5), "real-editor", 5))
        );

        // Without an EDITABLE state match, a widget exposing EditableText still works as fallback.
        let fallback_only = MockNode::new("frame", "frame").with_children(vec![
            MockNode::new("custom-editor", "text")
                .focused()
                .with_editable_text(6),
        ]);
        assert_eq!(
            find_focused_editable(fallback_only, focus_limits()),
            Some((("custom-editor", 6), "custom-editor", 6))
        );
    }

    #[test]
    fn reaches_editor_past_old_256_node_cap_and_bounds_elements_collection() {
        // Build a Kate-like UI with >400 nodes across toolbars and sidebars before the editor.
        let mut children = Vec::new();
        for _ in 0..8 {
            let group_children = (0..60)
                .map(|_| MockNode::new("toolbar-btn", "push button"))
                .collect();
            children.push(MockNode::new("group", "panel").with_children(group_children));
        }
        children.push(MockNode::new("editor-wrap", "panel").with_children(vec![
            MockNode::new("deep-kate-editor", "text")
                .focused()
                .editable_state()
                .with_editable_text(42),
        ]));
        let tree = MockNode::new("frame", "frame").with_children(children);

        // Old 256 cap would truncate before reaching node ~490; 2048 cap finds it cleanly.
        assert_eq!(
            find_focused_editable(tree.clone(), focus_limits()),
            Some((("deep-kate-editor", 42), "deep-kate-editor", 42))
        );
        assert_eq!(
            find_focused_editable(
                tree.clone(),
                ScanLimits {
                    max_nodes: 256,
                    max_depth: FOCUS_MAX_DEPTH,
                    timeout: FOCUS_TIMEOUT,
                }
            ),
            None
        );

        // elements() collection remains safely bounded at ELEMENTS_MAX_RESULTS (128).
        let collected = collect_nodes(
            tree,
            ScanLimits {
                max_nodes: ELEMENTS_MAX_NODES,
                max_depth: ELEMENTS_MAX_DEPTH,
                timeout: ELEMENTS_TIMEOUT,
            },
            ELEMENTS_MAX_RESULTS,
        );
        assert_eq!(collected.len(), ELEMENTS_MAX_RESULTS);
    }

    #[test]
    fn hidden_siblings_do_not_consume_queue_budget_and_focused_hidden_child_is_visited() {
        // 10 hidden tabs followed by the active showing tab, with a tight max_nodes=4 budget.
        let mut tabs: Vec<MockNode> = (0..10)
            .map(|_| MockNode::new("hidden-tab", "panel").hidden())
            .collect();
        tabs.push(MockNode::new("active-tab", "panel").with_children(vec![
            MockNode::new("editor", "text")
                .hidden()
                .focused()
                .editable_state()
                .with_editable_text(7),
        ]));
        let tree = MockNode::new("frame", "frame").with_children(tabs);

        let found = find_focused_editable(
            tree,
            ScanLimits {
                max_nodes: 4,
                max_depth: 8,
                timeout: FOCUS_TIMEOUT,
            },
        );
        assert_eq!(found, Some((("editor", 7), "editor", 7)));
    }

    #[test]
    fn skips_defunct_subtrees_and_respects_zero_timeout() {
        let tree = MockNode::new("frame", "frame").with_children(vec![
            MockNode::new("dead-pane", "panel")
                .defunct()
                .with_children(vec![
                    MockNode::new("dead-editor", "text")
                        .focused()
                        .editable_state()
                        .with_editable_text(0),
                ]),
            MockNode::new("live-editor", "text")
                .focused()
                .editable_state()
                .with_editable_text(8),
        ]);
        assert_eq!(
            find_focused_editable(tree.clone(), focus_limits()),
            Some((("live-editor", 8), "live-editor", 8))
        );
        assert_eq!(
            find_focused_editable(
                tree,
                ScanLimits {
                    max_nodes: FOCUS_MAX_NODES,
                    max_depth: FOCUS_MAX_DEPTH,
                    timeout: Duration::ZERO,
                }
            ),
            None
        );
    }

    #[test]
    fn focused_root_frame_still_traverses_to_editable_descendant() {
        let tree = MockNode::new("frame", "frame")
            .focused()
            .with_children(vec![
                MockNode::new("editor", "text")
                    .focused()
                    .editable_state()
                    .with_editable_text(11),
            ]);
        assert_eq!(
            find_focused_editable(tree, focus_limits()),
            Some((("editor", 11), "editor", 11))
        );
    }

    #[test]
    fn collect_nodes_skips_hidden_and_defunct_nodes_while_respecting_limit() {
        let tree = MockNode::new("frame", "frame").with_children(vec![
            MockNode::new("hidden-panel", "panel")
                .hidden()
                .with_children(vec![MockNode::new("hidden-child", "text")]),
            MockNode::new("dead-panel", "panel")
                .defunct()
                .with_children(vec![MockNode::new("dead-child", "text")]),
            MockNode::new("visible-a", "panel"),
            MockNode::new("visible-b", "text"),
            MockNode::new("visible-c", "push button"),
        ]);

        let collected = collect_nodes(
            tree,
            ScanLimits {
                max_nodes: ELEMENTS_MAX_NODES,
                max_depth: ELEMENTS_MAX_DEPTH,
                timeout: ELEMENTS_TIMEOUT,
            },
            3,
        );
        let ids: Vec<&str> = collected.into_iter().map(|n| n.id).collect();
        assert_eq!(ids, vec!["frame", "visible-a", "visible-b"]);
    }
}
