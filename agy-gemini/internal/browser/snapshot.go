package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	defaultSnapshotMaxChars = 12000
	maxSnapshotMaxChars     = 50000
	maxPatternLength        = 200
	maxPatternSearchLineLen = 2000
)

var (
	// ErrStaleSnapshot signals extension_error_code "stale_snapshot".
	ErrStaleSnapshot = errors.New("stale_snapshot")

	interactiveRoles = map[string]bool{
		"link":            true,
		"button":          true,
		"textbox":         true,
		"searchbox":       true,
		"combobox":        true,
		"checkbox":        true,
		"radio":           true,
		"switch":          true,
		"menuitem":        true,
		"menuitemcheckbox": true,
		"menuitemradio":   true,
		"tab":             true,
		"slider":          true,
		"spinbutton":      true,
		"option":          true,
		"listbox":         true,
		"treeitem":        true,
		"textarea":        true,
	}
)

// CDP Accessibility.AXNode wire shapes.
type axValue struct {
	Type  string `json:"type"`
	Value any    `json:"value"`
}

func (v *axValue) String() string {
	if v == nil || v.Value == nil {
		return ""
	}
	switch x := v.Value.(type) {
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%g", x)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

type axProperty struct {
	Name  string   `json:"name"`
	Value *axValue `json:"value"`
}

type axNode struct {
	NodeID           string       `json:"nodeId"`
	Ignored          bool         `json:"ignored"`
	Role             *axValue     `json:"role"`
	Name             *axValue     `json:"name"`
	Description      *axValue     `json:"description"`
	Value            *axValue     `json:"value"`
	Properties       []axProperty `json:"properties"`
	ChildIDs         []string     `json:"childIds"`
	BackendDOMNodeID int64        `json:"backendDOMNodeId"`
	ParentID         string       `json:"parentId"`
}

type getFullAXTreeResult struct {
	Nodes []axNode `json:"nodes"`
}

// ElementInfo holds metadata for a single element in a snapshot.
type ElementInfo struct {
	UID              string
	NodeID           string
	BackendDOMNodeID int64
	Role             string
	Name             string
	Value            string
	Href             string
	Description      string
	Depth            int
	Interactive      bool
	InViewport       bool
	Properties       map[string]string
	ChildUIDs        []string
	LineNum          int // 1-based line number in Snapshot.Lines
	LineText         string
}

// Snapshot is a cached accessibility snapshot of a browser page.
type Snapshot struct {
	ID         string
	Generation int64
	PageKey    string
	Scope      string
	Filter     string
	Verbose    bool
	URL        string
	Title      string
	Lines      []string
	Elements   []*ElementInfo
	ByUID      map[string]*ElementInfo
	ByNodeID   map[string]*ElementInfo
	Stale      bool
}

// CaptureSnapshot fetches the page's AX tree via CDP and builds a cached Snapshot.
func (m *Manager) CaptureSnapshot(ctx context.Context, sess *CDPSession, pageKey, scope, filter string, verbose bool) (*Snapshot, error) {
	if scope == "" {
		scope = "viewport"
	}
	if filter == "" {
		filter = "all"
	}
	if filter != "all" && filter != "interactive" {
		return nil, fmt.Errorf("invalid filter %q: must be \"all\" or \"interactive\"", filter)
	}

	var scopeRootBackendID int64
	var scopeRootNodeID string
	if strings.HasPrefix(scope, "uid:") {
		uid := strings.TrimPrefix(scope, "uid:")
		prev := m.LatestSnapshot(pageKey)
		if prev == nil || prev.Stale {
			return nil, ErrStaleSnapshot
		}
		el, ok := prev.ByUID[uid]
		if !ok {
			return nil, fmt.Errorf("uid %q not found in latest snapshot", uid)
		}
		scopeRootBackendID = el.BackendDOMNodeID
		scopeRootNodeID = el.NodeID
	} else if scope != "viewport" && scope != "full" {
		return nil, fmt.Errorf("invalid scope %q: must be \"viewport\", \"full\", or \"uid:<id>\"", scope)
	}

	raw, err := sess.Call(ctx, "Accessibility.getFullAXTree", nil)
	if err != nil {
		return nil, fmt.Errorf("Accessibility.getFullAXTree: %w", err)
	}
	var tree getFullAXTreeResult
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, fmt.Errorf("parse AX tree: %w", err)
	}

	// Best-effort fetch page URL & title.
	pageURL, pageTitle := fetchPageMeta(ctx, sess)

	// Index nodes by nodeId.
	byID := make(map[string]*axNode, len(tree.Nodes))
	hasParent := make(map[string]bool, len(tree.Nodes))
	for i := range tree.Nodes {
		n := &tree.Nodes[i]
		byID[n.NodeID] = n
	}
	for i := range tree.Nodes {
		for _, cid := range tree.Nodes[i].ChildIDs {
			hasParent[cid] = true
		}
	}

	// Find roots.
	var roots []*axNode
	if strings.HasPrefix(scope, "uid:") {
		for i := range tree.Nodes {
			n := &tree.Nodes[i]
			if (scopeRootBackendID != 0 && n.BackendDOMNodeID == scopeRootBackendID) || (scopeRootNodeID != "" && n.NodeID == scopeRootNodeID) {
				roots = append(roots, n)
				break
			}
		}
		if len(roots) == 0 {
			return nil, fmt.Errorf("subtree root %q no longer present in AX tree", scope)
		}
	} else {
		for i := range tree.Nodes {
			n := &tree.Nodes[i]
			if !hasParent[n.NodeID] {
				roots = append(roots, n)
			}
		}
		if len(roots) == 0 && len(tree.Nodes) > 0 {
			roots = append(roots, &tree.Nodes[0])
		}
	}

	gen := m.NextSnapshotGeneration()
	snap := &Snapshot{
		ID:         fmt.Sprintf("s%d", gen),
		Generation: gen,
		PageKey:    pageKey,
		Scope:      scope,
		Filter:     filter,
		Verbose:    verbose,
		URL:        pageURL,
		Title:      pageTitle,
		ByUID:      make(map[string]*ElementInfo),
		ByNodeID:   make(map[string]*ElementInfo),
	}

	// Pre-compute interactive subtree membership if filter == "interactive".
	keepSubtree := make(map[string]bool, len(tree.Nodes))
	if filter == "interactive" {
		visited := make(map[string]bool, len(tree.Nodes))
		var markInteractive func(id string) bool
		markInteractive = func(id string) bool {
			if visited[id] {
				return keepSubtree[id]
			}
			visited[id] = true
			n := byID[id]
			if n == nil {
				return false
			}
			role := strings.ToLower(n.Role.String())
			keep := !n.Ignored && interactiveRoles[role]
			for _, cid := range n.ChildIDs {
				if markInteractive(cid) {
					keep = true
				}
			}
			keepSubtree[id] = keep
			return keep
		}
		for _, r := range roots {
			markInteractive(r.NodeID)
		}
	}

	seq := 0
	visitedWalk := make(map[string]bool, len(tree.Nodes))
	var walk func(n *axNode, depth int, parent *ElementInfo)
	walk = func(n *axNode, depth int, parent *ElementInfo) {
		if n == nil || visitedWalk[n.NodeID] {
			return
		}
		visitedWalk[n.NodeID] = true

		role := n.Role.String()
		roleLower := strings.ToLower(role)
		name := strings.TrimSpace(n.Name.String())
		val := strings.TrimSpace(n.Value.String())
		desc := strings.TrimSpace(n.Description.String())

		props := make(map[string]string, len(n.Properties))
		href := ""
		offscreen := false
		for _, p := range n.Properties {
			if p.Value == nil {
				continue
			}
			ps := p.Value.String()
			props[p.Name] = ps
			switch p.Name {
			case "url", "href":
				href = ps
			case "offscreen":
				if ps == "true" {
					offscreen = true
				}
			}
		}

		// Viewport scope skips explicitly offscreen nodes (while still allowing non-offscreen descendants).
		if scope == "viewport" && offscreen {
			return
		}

		if filter == "interactive" && !keepSubtree[n.NodeID] {
			return
		}

		// Skip ignored or empty generic wrapper nodes while descending into their children.
		skipSelf := n.Ignored || roleLower == "none" || roleLower == "ignored" ||
			((roleLower == "generic" || roleLower == "genericcontainer" || roleLower == "inlinetextbox") && name == "" && val == "" && href == "" && !verbose)

		nextDepth := depth
		currentParent := parent
		if !skipSelf {
			seq++
			uid := fmt.Sprintf("%d_%d", gen, seq)
			el := &ElementInfo{
				UID:              uid,
				NodeID:           n.NodeID,
				BackendDOMNodeID: n.BackendDOMNodeID,
				Role:             role,
				Name:             name,
				Value:            val,
				Href:             href,
				Description:      desc,
				Depth:            depth,
				Interactive:      interactiveRoles[roleLower],
				InViewport:       !offscreen,
				Properties:       props,
			}
			el.LineText = formatElementLine(el, verbose)
			el.LineNum = len(snap.Lines) + 1

			snap.Lines = append(snap.Lines, el.LineText)
			snap.Elements = append(snap.Elements, el)
			snap.ByUID[uid] = el
			snap.ByNodeID[n.NodeID] = el
			if parent != nil {
				parent.ChildUIDs = append(parent.ChildUIDs, uid)
			}
			nextDepth = depth + 1
			currentParent = el
		}

		for _, cid := range n.ChildIDs {
			if child := byID[cid]; child != nil {
				walk(child, nextDepth, currentParent)
			}
		}
	}

	for _, r := range roots {
		walk(r, 0, nil)
	}

	m.StoreSnapshot(pageKey, snap)
	return snap, nil
}

func formatElementLine(el *ElementInfo, verbose bool) string {
	var b strings.Builder
	for i := 0; i < el.Depth && i < 16; i++ {
		b.WriteString("  ")
	}
	b.WriteString("[")
	b.WriteString(el.UID)
	b.WriteString("] ")
	b.WriteString(el.Role)
	if el.Name != "" {
		b.WriteString(" ")
		b.WriteString(quoteCompact(el.Name, 200))
	}
	if el.Value != "" && el.Value != el.Name {
		b.WriteString(" value=")
		b.WriteString(quoteCompact(el.Value, 120))
	}
	if el.Href != "" {
		b.WriteString(" href=")
		b.WriteString(quoteCompact(el.Href, 240))
	}

	// Include concise state flags in default mode, or all properties in verbose mode.
	stateKeys := []string{"disabled", "checked", "expanded", "selected", "focused", "required", "readonly", "level", "pressed", "modal"}
	if verbose {
		if el.Description != "" {
			b.WriteString(" description=")
			b.WriteString(quoteCompact(el.Description, 160))
		}
		for k, v := range el.Properties {
			if k == "url" || k == "href" || v == "" || v == "false" {
				continue
			}
			b.WriteString(" ")
			b.WriteString(k)
			if v != "true" {
				b.WriteString("=")
				b.WriteString(quoteCompact(v, 100))
			}
		}
	} else {
		for _, k := range stateKeys {
			v, ok := el.Properties[k]
			if !ok || v == "" || v == "false" {
				continue
			}
			b.WriteString(" ")
			b.WriteString(k)
			if v != "true" {
				b.WriteString("=")
				b.WriteString(v)
			}
		}
	}
	return b.String()
}

func quoteCompact(s string, maxLen int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxLen {
		s = s[:maxLen-3] + "..."
	}
	return fmt.Sprintf("%q", s)
}

func fetchPageMeta(ctx context.Context, sess *CDPSession) (string, string) {
	raw, err := sess.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    `({url: String(location.href || ""), title: String(document.title || "")})`,
		"returnByValue": true,
	})
	if err != nil {
		return "", ""
	}
	var resp struct {
		Result struct {
			Value struct {
				URL   string `json:"url"`
				Title string `json:"title"`
			} `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", ""
	}
	return resp.Result.Value.URL, resp.Result.Value.Title
}

// RenderSnapshotSlice formats a slice of a cached snapshot respecting startLine (1-based),
// endLine (1-based inclusive, 0 = unbounded), and maxChars.
func RenderSnapshotSlice(snap *Snapshot, startLine, endLine, maxChars int) (text string, shownStart, shownEnd int) {
	if maxChars <= 0 {
		maxChars = defaultSnapshotMaxChars
	}
	if maxChars > maxSnapshotMaxChars {
		maxChars = maxSnapshotMaxChars
	}
	total := len(snap.Lines)
	if total == 0 {
		header := fmt.Sprintf("snapshot_id=%s page=%s lines 0-0 of 0", snap.ID, snap.PageKey)
		if snap.Title != "" || snap.URL != "" {
			header += fmt.Sprintf(" | %s (%s)", snap.Title, snap.URL)
		}
		return header + "\n(empty accessibility tree)", 0, 0
	}

	if startLine <= 0 {
		startLine = 1
	}
	if startLine > total {
		header := fmt.Sprintf("snapshot_id=%s page=%s lines %d-%d of %d (past end)", snap.ID, snap.PageKey, startLine, total, total)
		return header, 0, 0
	}
	if endLine <= 0 || endLine > total {
		endLine = total
	}
	if endLine < startLine {
		endLine = startLine
	}

	var bodyLines []string
	usedChars := 0
	shownStart = startLine
	shownEnd = startLine - 1

	for lineIdx := startLine; lineIdx <= endLine; lineIdx++ {
		line := snap.Lines[lineIdx-1]
		addLen := len(line) + 1
		if len(bodyLines) > 0 && usedChars+addLen > maxChars {
			break
		}
		bodyLines = append(bodyLines, line)
		usedChars += addLen
		shownEnd = lineIdx
	}

	var out strings.Builder
	fmt.Fprintf(&out, "snapshot_id=%s page=%s lines %d-%d of %d", snap.ID, snap.PageKey, shownStart, shownEnd, total)
	if snap.Title != "" || snap.URL != "" {
		fmt.Fprintf(&out, " | %s (%s)", snap.Title, snap.URL)
	}
	out.WriteString("\n")
	out.WriteString(strings.Join(bodyLines, "\n"))
	if shownEnd < total {
		fmt.Fprintf(&out, "\n... (%d more lines; call browser_snapshot with snapshot_id=%q start_line=%d to read on)", total-shownEnd, snap.ID, shownEnd+1)
	}
	return out.String(), shownStart, shownEnd
}

// ValidateAndCompilePattern validates the restricted safe regex subset documented in
// browser_find (by="pattern") and returns a case-insensitive compiled *regexp.Regexp.
//
// Refused constructs:
//   - pattern longer than 200 chars
//   - {n,m} quantifier counts
//   - back-references (\1 .. \9)
//   - lookarounds ((?= (?! (?<= (?<!)
//   - quantified groups such as (ab)+ or (a|b)*
//   - consecutive quantifiers such as a++, a*?, a+?
func ValidateAndCompilePattern(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, errors.New("pattern must not be empty")
	}
	if len(pattern) > maxPatternLength {
		return nil, fmt.Errorf("pattern exceeds maximum length of %d characters", maxPatternLength)
	}

	inClass := false
	lastToken := "none" // "none", "atom", "group_end", "quantifier", "anchor", "alt", "group_start"

	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]

		if inClass {
			if ch == '\\' {
				if i+1 >= len(pattern) {
					return nil, errors.New("trailing backslash in character class")
				}
				next := pattern[i+1]
				if next >= '1' && next <= '9' {
					return nil, errors.New("back-references are not allowed in pattern")
				}
				i++
				continue
			}
			if ch == ']' {
				inClass = false
				lastToken = "atom"
			}
			continue
		}

		switch ch {
		case '\\':
			if i+1 >= len(pattern) {
				return nil, errors.New("trailing backslash in pattern")
			}
			next := pattern[i+1]
			if next >= '1' && next <= '9' {
				return nil, errors.New("back-references are not allowed in pattern")
			}
			i++
			lastToken = "atom"
		case '[':
			inClass = true
		case '(':
			if i+1 < len(pattern) && pattern[i+1] == '?' {
				return nil, errors.New("lookarounds and special group extensions are not allowed in pattern")
			}
			lastToken = "group_start"
		case ')':
			lastToken = "group_end"
		case '|':
			lastToken = "alt"
		case '^', '$':
			lastToken = "anchor"
		case '{', '}':
			return nil, errors.New("brace quantifiers {n,m} are not allowed in pattern")
		case '?', '*', '+':
			if lastToken == "group_end" {
				return nil, errors.New("quantified groups such as (ab)+ are not allowed in pattern")
			}
			if lastToken == "quantifier" {
				return nil, errors.New("consecutive quantifiers are not allowed in pattern")
			}
			if lastToken != "atom" {
				return nil, fmt.Errorf("quantifier %q must follow a single character or character class", string(ch))
			}
			lastToken = "quantifier"
		default:
			lastToken = "atom"
		}
	}
	if inClass {
		return nil, errors.New("unclosed character class in pattern")
	}

	re, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid pattern: %w", err)
	}
	return re, nil
}
