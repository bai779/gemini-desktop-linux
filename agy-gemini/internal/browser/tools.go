package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"agy-gemini/internal/tools"
)

const (
	groupBrowser     = "desktop_browser_tools_agent"
	maxWaitTimeoutMS = 12000
	defaultWaitMS    = 5000
)

// Service exposes the 13 desktop_browser_tools_agent operations backed by a CDP Manager.
type Service struct {
	mgr *Manager
}

// NewService constructs a browser tool Service with the given CDP configuration.
func NewService(cfg Config) *Service {
	return &Service{mgr: NewManager(cfg)}
}

// Manager returns the underlying CDP Manager.
func (s *Service) Manager() *Manager {
	return s.mgr
}

// Close closes all active CDP WebSocket sessions.
func (s *Service) Close() {
	s.mgr.Close()
}

// Register registers all 13 desktop_browser_tools_agent operations in reg.
func (s *Service) Register(reg *tools.Registry) {
	if reg == nil {
		return
	}
	targetProp := map[string]any{
		"type": "string",
		"enum": []string{TargetInApp, TargetCUAExtension, TargetUserBrowser},
	}
	phaseProp := map[string]any{"type": "string"}
	pageIDProp := map[string]any{"type": "string"}

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_list_pages",
		Description: "Lists the open browser tabs in the active browser target with their page_id, URL and title.",
		ReadOnly:    true,
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"scope":          map[string]any{"type": "string"},
				"limit":          map[string]any{"type": "integer"},
				"browser_target": targetProp,
				"phase":          phaseProp,
			},
		},
	}, s.handleListPages)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_new_page",
		Description: "Opens a new tab at the given URL in the target browser and makes it the current page.",
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url":            map[string]any{"type": "string"},
				"background":     map[string]any{"type": "boolean"},
				"browser_target": targetProp,
				"phase":          phaseProp,
			},
			"required": []string{"url"},
		},
	}, s.handleNewPage)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_select_page",
		Description: "Makes an existing tab the current page for subsequent browser_* calls.",
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"page_id":        pageIDProp,
				"bring_to_front": map[string]any{"type": "boolean"},
				"browser_target": targetProp,
				"phase":          phaseProp,
			},
			"required": []string{"page_id"},
		},
	}, s.handleSelectPage)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_navigate",
		Description: "Navigates a browser tab to a URL, back, forward, or reload.",
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"type":           map[string]any{"type": "string"},
				"url":            map[string]any{"type": "string"},
				"page_id":        pageIDProp,
				"ignore_cache":   map[string]any{"type": "boolean"},
				"browser_target": targetProp,
				"phase":          phaseProp,
			},
		},
	}, s.handleNavigate)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_snapshot",
		Description: "Returns the accessibility tree of the current viewport or cached snapshot lines as text.",
		ReadOnly:    true,
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"page_id":        pageIDProp,
				"scope":          map[string]any{"type": "string"},
				"filter":         map[string]any{"type": "string"},
				"max_chars":      map[string]any{"type": "integer"},
				"verbose":        map[string]any{"type": "boolean"},
				"snapshot_id":    map[string]any{"type": "string"},
				"start_line":     map[string]any{"type": "integer"},
				"end_line":       map[string]any{"type": "integer"},
				"browser_target": targetProp,
				"phase":          phaseProp,
			},
		},
	}, s.handleSnapshot)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_find",
		Description: "Finds elements on the page by text, role, CSS selector, or safe regex pattern.",
		ReadOnly:    true,
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":          map[string]any{"type": "string"},
				"by":             map[string]any{"type": "string"},
				"snapshot_id":    map[string]any{"type": "string"},
				"page_id":        pageIDProp,
				"limit":          map[string]any{"type": "integer"},
				"browser_target": targetProp,
				"phase":          phaseProp,
			},
			"required": []string{"query"},
		},
	}, s.handleFind)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_scroll",
		Description: "Scrolls a tab by page/half/end in a direction or scrolls an element uid into view.",
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"page_id":          pageIDProp,
				"uid":              map[string]any{"type": "string"},
				"direction":        map[string]any{"type": "string"},
				"amount":           map[string]any{"type": "string"},
				"include_snapshot": map[string]any{"type": "boolean"},
				"browser_target":   targetProp,
				"phase":            phaseProp,
			},
		},
	}, s.handleScroll)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_click",
		Description: "Clicks or double-clicks the element with the given uid from the latest snapshot.",
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"uid":              map[string]any{"type": "string"},
				"page_id":          pageIDProp,
				"double_click":     map[string]any{"type": "boolean"},
				"include_snapshot": map[string]any{"type": "boolean"},
				"browser_target":   targetProp,
				"phase":            phaseProp,
			},
			"required": []string{"uid"},
		},
	}, s.handleClick)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_fill",
		Description: "Sets the value of an input, textarea, select, checkbox, or radio element identified by uid.",
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"uid":              map[string]any{"type": "string"},
				"value":            map[string]any{"type": "string"},
				"page_id":          pageIDProp,
				"include_snapshot": map[string]any{"type": "boolean"},
				"browser_target":   targetProp,
				"phase":            phaseProp,
			},
			"required": []string{"uid", "value"},
		},
	}, s.handleFill)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_fill_form",
		Description: "Fills multiple form fields in one call using uids from the latest snapshot.",
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"elements": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"uid":   map[string]any{"type": "string"},
							"value": map[string]any{"type": "string"},
						},
						"required": []string{"uid", "value"},
					},
				},
				"page_id":          pageIDProp,
				"include_snapshot": map[string]any{"type": "boolean"},
				"browser_target":   targetProp,
				"phase":            phaseProp,
			},
			"required": []string{"elements"},
		},
	}, s.handleFillForm)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_wait_for",
		Description: "Waits until the given text appears on the page (capped at 12000ms).",
		ReadOnly:    true,
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text":           map[string]any{"type": "string"},
				"page_id":        pageIDProp,
				"timeout_ms":     map[string]any{"type": "integer"},
				"browser_target": targetProp,
				"phase":          phaseProp,
			},
			"required": []string{"text"},
		},
	}, s.handleWaitFor)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_handle_dialog",
		Description: "Accepts or dismisses a JavaScript dialog (alert, confirm, prompt, beforeunload).",
		Gate:        "browser_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":         map[string]any{"type": "string"},
				"prompt_text":    map[string]any{"type": "string"},
				"page_id":        pageIDProp,
				"browser_target": targetProp,
				"phase":          phaseProp,
			},
			"required": []string{"action"},
		},
	}, s.handleDialog)

	reg.Register(tools.ToolSpec{
		Group:       groupBrowser,
		Name:        "browser_evaluate_script",
		Description: "Runs a JavaScript function in the page and returns its JSON-serializable result (requires approval).",
		Destructive: true,
		Gate:        "browser_script_tools",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"function":       map[string]any{"type": "string"},
				"args":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"page_id":        pageIDProp,
				"browser_target": targetProp,
				"phase":          phaseProp,
			},
			"required": []string{"function"},
		},
	}, s.handleEvaluateScript)
}

func staleSnapshotResult(msg string) tools.ToolResult {
	return tools.ToolResult{
		Output: map[string]any{
			"extension_error_code": "stale_snapshot",
			"error":                msg,
		},
		Error:   msg,
		IsError: true,
	}
}

func checkBlockingDialog(sess *CDPSession) *tools.ToolResult {
	if dlg := sess.PendingDialog(); dlg != nil {
		msg := fmt.Sprintf("a JavaScript %s dialog is blocking the page (%q); call browser_handle_dialog first", dlg.Type, dlg.Message)
		res := tools.ToolResult{
			Output: map[string]any{
				"extension_error_code": "dialog_open",
				"dialog_type":          dlg.Type,
				"dialog_message":       dlg.Message,
				"error":                msg,
			},
			Error:   msg,
			IsError: true,
		}
		return &res
	}
	return nil
}

func validateHTTPURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid url %q: %w", raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("url must be an absolute http(s) URL, got %q", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("url missing host: %q", raw)
	}
	return nil
}

func (s *Service) handleListPages(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	browserTarget := tools.ArgString(args, "browser_target", "")
	limit := tools.ArgInt(args, "limit", 30)
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}

	target, _, err := s.mgr.ResolveTargetAndPage(browserTarget, "")
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	pages, err := s.mgr.ListPages(ctx, target)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}

	selectedBare := s.mgr.SelectedPage(target)
	// Put selected tab first if present.
	ordered := make([]PageTarget, 0, len(pages))
	for _, p := range pages {
		if p.ID == selectedBare && selectedBare != "" {
			ordered = append(ordered, p)
		}
	}
	for _, p := range pages {
		if p.ID != selectedBare || selectedBare == "" {
			ordered = append(ordered, p)
		}
	}

	total := len(ordered)
	if len(ordered) > limit {
		ordered = ordered[:limit]
	}

	rows := make([]map[string]any, 0, len(ordered))
	var lines []string
	for _, p := range ordered {
		isSel := selectedBare != "" && p.ID == selectedBare
		prefixed := p.PrefixedID()
		rows = append(rows, map[string]any{
			"page_id":  prefixed,
			"url":      p.URL,
			"title":    p.Title,
			"selected": isSel,
		})
		marker := ""
		if isSel {
			marker = " [selected]"
		}
		lines = append(lines, fmt.Sprintf("%s%s | %s | %s", prefixed, marker, p.Title, p.URL))
	}
	if total > len(ordered) {
		lines = append(lines, fmt.Sprintf("... and %d more tabs", total-len(ordered)))
	}

	return tools.OKResult(map[string]any{
		"browser_target": target,
		"pages":          rows,
		"total":          total,
		"text":           strings.Join(lines, "\n"),
	})
}

func (s *Service) handleNewPage(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	rawURL := strings.TrimSpace(tools.ArgString(args, "url", ""))
	if err := validateHTTPURL(rawURL); err != nil {
		return tools.ErrorResult(err.Error())
	}
	background := tools.ArgBool(args, "background", false)
	browserTarget := tools.ArgString(args, "browser_target", "")

	target, _, err := s.mgr.ResolveTargetAndPage(browserTarget, "")
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	pt, err := s.mgr.NewPage(ctx, target, rawURL, background)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	return tools.OKResult(map[string]any{
		"page_id":        pt.PrefixedID(),
		"browser_target": target,
		"url":            pt.URL,
		"title":          pt.Title,
		"background":     background,
	})
}

func (s *Service) handleSelectPage(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	pageID := strings.TrimSpace(tools.ArgString(args, "page_id", ""))
	if pageID == "" {
		return tools.ErrorResult("page_id is required")
	}
	bringToFront := tools.ArgBool(args, "bring_to_front", true)
	browserTarget := tools.ArgString(args, "browser_target", "")

	target, bareID, err := s.mgr.ResolveTargetAndPage(browserTarget, pageID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if bareID == "" {
		return tools.ErrorResult("page_id is required")
	}

	pages, err := s.mgr.ListPages(ctx, target)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	var found *PageTarget
	for i := range pages {
		if pages[i].ID == bareID {
			found = &pages[i]
			break
		}
	}
	if found == nil {
		return tools.ErrorfResult("page %q not found in browser target %q", FormatPageID(target, bareID), target)
	}

	if bringToFront {
		if err := s.mgr.ActivatePage(ctx, target, bareID); err != nil {
			return tools.ErrorResult(err.Error())
		}
	}
	s.mgr.SetSelectedPage(target, bareID)

	return tools.OKResult(map[string]any{
		"page_id":        found.PrefixedID(),
		"browser_target": target,
		"url":            found.URL,
		"title":          found.Title,
		"brought_front":  bringToFront,
	})
}

func (s *Service) handleNavigate(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	navType := strings.ToLower(strings.TrimSpace(tools.ArgString(args, "type", "url")))
	if navType == "" {
		navType = "url"
	}
	rawURL := strings.TrimSpace(tools.ArgString(args, "url", ""))
	pageID := strings.TrimSpace(tools.ArgString(args, "page_id", ""))
	ignoreCache := tools.ArgBool(args, "ignore_cache", false)
	browserTarget := tools.ArgString(args, "browser_target", "")

	target, bareID, err := s.mgr.ResolveTargetAndPage(browserTarget, pageID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}

	if navType == "url" {
		if err := validateHTTPURL(rawURL); err != nil {
			return tools.ErrorResult(err.Error())
		}
		// Schema rule: if there is no current page yet for type "url", open a new tab instead of hijacking user tabs.
		if bareID == "" {
			pt, err := s.mgr.NewPage(ctx, target, rawURL, false)
			if err != nil {
				return tools.ErrorResult(err.Error())
			}
			return tools.OKResult(map[string]any{
				"page_id":        pt.PrefixedID(),
				"browser_target": target,
				"type":           "url",
				"url":            rawURL,
				"opened_new_tab": true,
			})
		}
	} else if bareID == "" {
		return tools.ErrorfResult("navigation type %q requires an existing page_id or selected page", navType)
	}

	target, bareID, sess, err := s.mgr.EnsureSession(ctx, target, bareID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if blocked := checkBlockingDialog(sess); blocked != nil {
		return *blocked
	}
	pageKey := FormatPageID(target, bareID)

	switch navType {
	case "url":
		if _, err := sess.Call(ctx, "Page.navigate", map[string]any{"url": rawURL}); err != nil {
			return tools.ErrorResult(err.Error())
		}
	case "reload":
		if _, err := sess.Call(ctx, "Page.reload", map[string]any{"ignoreCache": ignoreCache}); err != nil {
			return tools.ErrorResult(err.Error())
		}
	case "back", "forward":
		rawHist, err := sess.Call(ctx, "Page.getNavigationHistory", nil)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		var hist struct {
			CurrentIndex int `json:"currentIndex"`
			Entries      []struct {
				ID  int    `json:"id"`
				URL string `json:"url"`
			} `json:"entries"`
		}
		if err := json.Unmarshal(rawHist, &hist); err != nil {
			return tools.ErrorfResult("parse navigation history: %v", err)
		}
		nextIdx := hist.CurrentIndex - 1
		if navType == "forward" {
			nextIdx = hist.CurrentIndex + 1
		}
		if nextIdx < 0 || nextIdx >= len(hist.Entries) {
			return tools.ErrorfResult("cannot navigate %s: at boundary of history", navType)
		}
		entry := hist.Entries[nextIdx]
		if _, err := sess.Call(ctx, "Page.navigateToHistoryEntry", map[string]any{"entryId": entry.ID}); err != nil {
			return tools.ErrorResult(err.Error())
		}
		rawURL = entry.URL
	default:
		return tools.ErrorfResult("invalid navigation type %q: must be url, back, forward, or reload", navType)
	}

	s.mgr.InvalidateSnapshot(pageKey)
	return tools.OKResult(map[string]any{
		"page_id":        pageKey,
		"browser_target": target,
		"type":           navType,
		"url":            rawURL,
	})
}

func (s *Service) handleSnapshot(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	pageID := tools.ArgString(args, "page_id", "")
	browserTarget := tools.ArgString(args, "browser_target", "")
	scope := tools.ArgString(args, "scope", "")
	filter := tools.ArgString(args, "filter", "")
	snapshotID := strings.TrimSpace(tools.ArgString(args, "snapshot_id", ""))
	startLine := tools.ArgInt(args, "start_line", 0)
	endLine := tools.ArgInt(args, "end_line", 0)
	maxChars := tools.ArgInt(args, "max_chars", defaultSnapshotMaxChars)
	_, hasVerbose := args["verbose"]
	verbose := tools.ArgBool(args, "verbose", false)

	readingCached := snapshotID != "" || startLine > 0 || endLine > 0
	if readingCached && (scope != "" || filter != "" || hasVerbose) {
		return tools.ErrorResult("snapshot_id, start_line, and end_line cannot be combined with scope, filter, or verbose")
	}

	target, bareID, sess, err := s.mgr.EnsureSession(ctx, browserTarget, pageID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if blocked := checkBlockingDialog(sess); blocked != nil {
		return *blocked
	}
	pageKey := FormatPageID(target, bareID)

	var snap *Snapshot
	if readingCached {
		snap = s.mgr.LatestSnapshot(pageKey)
		if snap == nil || snap.Stale {
			return staleSnapshotResult("cached snapshot is stale or missing; take a new browser_snapshot")
		}
		if snapshotID != "" && snap.ID != snapshotID {
			return staleSnapshotResult(fmt.Sprintf("snapshot_id %q is stale (latest is %q); take a new browser_snapshot", snapshotID, snap.ID))
		}
	} else {
		snap, err = s.mgr.CaptureSnapshot(ctx, sess, pageKey, scope, filter, verbose)
		if err != nil {
			if errors.Is(err, ErrStaleSnapshot) {
				return staleSnapshotResult("referenced uid snapshot is stale; take a new browser_snapshot")
			}
			return tools.ErrorResult(err.Error())
		}
	}

	rendered, shownStart, shownEnd := RenderSnapshotSlice(snap, startLine, endLine, maxChars)
	return tools.OKResult(map[string]any{
		"page_id":        pageKey,
		"browser_target": target,
		"snapshot_id":    snap.ID,
		"start_line":     shownStart,
		"end_line":       shownEnd,
		"total_lines":    len(snap.Lines),
		"snapshot":       rendered,
	})
}

func (s *Service) handleFind(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	query := tools.ArgString(args, "query", "")
	if strings.TrimSpace(query) == "" {
		return tools.ErrorResult("query is required")
	}
	by := strings.ToLower(strings.TrimSpace(tools.ArgString(args, "by", "text")))
	if by == "" {
		by = "text"
	}
	snapshotID := strings.TrimSpace(tools.ArgString(args, "snapshot_id", ""))
	pageID := tools.ArgString(args, "page_id", "")
	browserTarget := tools.ArgString(args, "browser_target", "")
	limit := tools.ArgInt(args, "limit", 20)
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	target, bareID, sess, err := s.mgr.EnsureSession(ctx, browserTarget, pageID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if blocked := checkBlockingDialog(sess); blocked != nil {
		return *blocked
	}
	pageKey := FormatPageID(target, bareID)

	switch by {
	case "pattern":
		re, err := ValidateAndCompilePattern(query)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		snap := s.mgr.LatestSnapshot(pageKey)
		if snapshotID != "" {
			if snap == nil || snap.Stale || snap.ID != snapshotID {
				return staleSnapshotResult(fmt.Sprintf("snapshot_id %q is stale; take a new browser_snapshot", snapshotID))
			}
		} else if snap == nil || snap.Stale {
			snap, err = s.mgr.CaptureSnapshot(ctx, sess, pageKey, "full", "all", false)
			if err != nil {
				return tools.ErrorResult(err.Error())
			}
		}

		var hits []string
		totalMatches := 0
		for idx, line := range snap.Lines {
			searchable := line
			if len(searchable) > maxPatternSearchLineLen {
				searchable = searchable[:maxPatternSearchLineLen]
			}
			if re.MatchString(searchable) {
				totalMatches++
				if len(hits) < limit {
					hits = append(hits, fmt.Sprintf("%d: %s", idx+1, line))
				}
			}
		}
		return tools.OKResult(map[string]any{
			"page_id":       pageKey,
			"snapshot_id":   snap.ID,
			"by":            "pattern",
			"total_matches": totalMatches,
			"matches":       hits,
			"text":          strings.Join(hits, "\n"),
		})

	case "text", "role":
		snap := s.mgr.LatestSnapshot(pageKey)
		if snap == nil || snap.Stale {
			snap, err = s.mgr.CaptureSnapshot(ctx, sess, pageKey, "full", "all", false)
			if err != nil {
				return tools.ErrorResult(err.Error())
			}
		}
		qLower := strings.ToLower(strings.TrimSpace(query))
		var hits []string
		var uids []string
		totalMatches := 0
		for _, el := range snap.Elements {
			matched := false
			if by == "text" {
				matched = strings.Contains(strings.ToLower(el.Name), qLower) ||
					strings.Contains(strings.ToLower(el.Value), qLower) ||
					strings.Contains(strings.ToLower(el.Description), qLower)
			} else {
				matched = strings.EqualFold(el.Role, qLower)
			}
			if matched {
				totalMatches++
				if len(hits) < limit {
					hits = append(hits, strings.TrimSpace(el.LineText))
					uids = append(uids, el.UID)
				}
			}
		}
		return tools.OKResult(map[string]any{
			"page_id":       pageKey,
			"snapshot_id":   snap.ID,
			"by":            by,
			"total_matches": totalMatches,
			"uids":          uids,
			"matches":       hits,
			"text":          strings.Join(hits, "\n"),
		})

	case "selector":
		// Resolve matching DOM nodes via DOM.getDocument + DOM.querySelectorAll, then map to snapshot UIDs.
		snap := s.mgr.LatestSnapshot(pageKey)
		if snap == nil || snap.Stale {
			snap, err = s.mgr.CaptureSnapshot(ctx, sess, pageKey, "full", "all", false)
			if err != nil {
				return tools.ErrorResult(err.Error())
			}
		}
		docRaw, err := sess.Call(ctx, "DOM.getDocument", map[string]any{"depth": 0})
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		var docResp struct {
			Root struct {
				NodeID int64 `json:"nodeId"`
			} `json:"root"`
		}
		if err := json.Unmarshal(docRaw, &docResp); err != nil {
			return tools.ErrorfResult("parse DOM.getDocument: %v", err)
		}
		qRaw, err := sess.Call(ctx, "DOM.querySelectorAll", map[string]any{
			"nodeId":   docResp.Root.NodeID,
			"selector": query,
		})
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		var qResp struct {
			NodeIDs []int64 `json:"nodeIds"`
		}
		if err := json.Unmarshal(qRaw, &qResp); err != nil {
			return tools.ErrorfResult("parse DOM.querySelectorAll: %v", err)
		}

		byBackend := make(map[int64]*ElementInfo, len(snap.Elements))
		for _, el := range snap.Elements {
			if el.BackendDOMNodeID != 0 {
				byBackend[el.BackendDOMNodeID] = el
			}
		}

		var hits []string
		var uids []string
		totalMatches := len(qResp.NodeIDs)
		for _, nid := range qResp.NodeIDs {
			if len(hits) >= limit {
				break
			}
			descRaw, derr := sess.Call(ctx, "DOM.describeNode", map[string]any{"nodeId": nid})
			if derr != nil {
				continue
			}
			var desc struct {
				Node struct {
					BackendNodeID int64  `json:"backendNodeId"`
					LocalName     string `json:"localName"`
				} `json:"node"`
			}
			if err := json.Unmarshal(descRaw, &desc); err != nil {
				continue
			}
			if el, ok := byBackend[desc.Node.BackendNodeID]; ok {
				hits = append(hits, strings.TrimSpace(el.LineText))
				uids = append(uids, el.UID)
			} else {
				hits = append(hits, fmt.Sprintf("[dom:%d] %s", desc.Node.BackendNodeID, desc.Node.LocalName))
			}
		}
		return tools.OKResult(map[string]any{
			"page_id":       pageKey,
			"snapshot_id":   snap.ID,
			"by":            "selector",
			"total_matches": totalMatches,
			"uids":          uids,
			"matches":       hits,
			"text":          strings.Join(hits, "\n"),
		})

	default:
		return tools.ErrorfResult("invalid by %q: must be text, role, selector, or pattern", by)
	}
}

func (s *Service) lookupElement(pageKey, uid string) (*ElementInfo, *tools.ToolResult) {
	snap := s.mgr.LatestSnapshot(pageKey)
	if snap == nil || snap.Stale {
		res := staleSnapshotResult("no valid snapshot for page; call browser_snapshot first")
		return nil, &res
	}
	el, ok := snap.ByUID[uid]
	if !ok {
		res := tools.ErrorfResult("uid %q not found in latest snapshot %s", uid, snap.ID)
		return nil, &res
	}
	return el, nil
}

func (s *Service) handleScroll(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	pageID := tools.ArgString(args, "page_id", "")
	browserTarget := tools.ArgString(args, "browser_target", "")
	uid := strings.TrimSpace(tools.ArgString(args, "uid", ""))
	direction := strings.ToLower(strings.TrimSpace(tools.ArgString(args, "direction", "down")))
	amount := strings.ToLower(strings.TrimSpace(tools.ArgString(args, "amount", "page")))
	includeSnapshot := tools.ArgBool(args, "include_snapshot", false)

	target, bareID, sess, err := s.mgr.EnsureSession(ctx, browserTarget, pageID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if blocked := checkBlockingDialog(sess); blocked != nil {
		return *blocked
	}
	pageKey := FormatPageID(target, bareID)

	if uid != "" {
		el, errRes := s.lookupElement(pageKey, uid)
		if errRes != nil {
			return *errRes
		}
		if el.BackendDOMNodeID != 0 {
			if _, err := sess.Call(ctx, "DOM.scrollIntoViewIfNeeded", map[string]any{
				"backendNodeId": el.BackendDOMNodeID,
			}); err != nil {
				return tools.ErrorResult(err.Error())
			}
		}
	} else {
		switch direction {
		case "down", "up", "left", "right":
		default:
			return tools.ErrorfResult("invalid direction %q: must be down, up, left, or right", direction)
		}
		switch amount {
		case "page", "half", "end":
		default:
			return tools.ErrorfResult("invalid amount %q: must be page, half, or end", amount)
		}
		expr := fmt.Sprintf(`(() => {
			const dir = %q, amt = %q;
			const vh = window.innerHeight || 800;
			const vw = window.innerWidth || 1200;
			const factor = amt === "half" ? 0.5 : 1.0;
			if (amt === "end") {
				if (dir === "down") window.scrollTo(window.scrollX, document.documentElement.scrollHeight);
				else if (dir === "up") window.scrollTo(window.scrollX, 0);
				else if (dir === "right") window.scrollTo(document.documentElement.scrollWidth, window.scrollY);
				else if (dir === "left") window.scrollTo(0, window.scrollY);
			} else {
				const dx = dir === "right" ? vw * factor : (dir === "left" ? -vw * factor : 0);
				const dy = dir === "down" ? vh * factor : (dir === "up" ? -vh * factor : 0);
				window.scrollBy(dx, dy);
			}
			return {x: Math.round(window.scrollX), y: Math.round(window.scrollY)};
		})()`, direction, amount)
		if _, err := sess.Call(ctx, "Runtime.evaluate", map[string]any{
			"expression":    expr,
			"returnByValue": true,
		}); err != nil {
			return tools.ErrorResult(err.Error())
		}
	}

	// Read current scroll position best-effort.
	scrollPos := readScrollPosition(ctx, sess)
	s.mgr.InvalidateSnapshot(pageKey)

	out := map[string]any{
		"page_id":        pageKey,
		"browser_target": target,
		"scroll_x":       scrollPos.X,
		"scroll_y":       scrollPos.Y,
	}
	if includeSnapshot {
		if snap, err := s.mgr.CaptureSnapshot(ctx, sess, pageKey, "viewport", "all", false); err == nil {
			text, _, _ := RenderSnapshotSlice(snap, 1, 0, defaultSnapshotMaxChars)
			out["snapshot_id"] = snap.ID
			out["snapshot"] = text
		}
	}
	return tools.OKResult(out)
}

func readScrollPosition(ctx context.Context, sess *CDPSession) struct{ X, Y int } {
	var pos struct{ X, Y int }
	raw, err := sess.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    `({x: Math.round(window.scrollX || 0), y: Math.round(window.scrollY || 0)})`,
		"returnByValue": true,
	})
	if err != nil {
		return pos
	}
	var resp struct {
		Result struct {
			Value struct {
				X int `json:"x"`
				Y int `json:"y"`
			} `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &resp); err == nil {
		pos.X = resp.Result.Value.X
		pos.Y = resp.Result.Value.Y
	}
	return pos
}

func (s *Service) handleClick(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	uid := strings.TrimSpace(tools.ArgString(args, "uid", ""))
	if uid == "" {
		return tools.ErrorResult("uid is required")
	}
	pageID := tools.ArgString(args, "page_id", "")
	browserTarget := tools.ArgString(args, "browser_target", "")
	doubleClick := tools.ArgBool(args, "double_click", false)
	includeSnapshot := tools.ArgBool(args, "include_snapshot", false)

	target, bareID, sess, err := s.mgr.EnsureSession(ctx, browserTarget, pageID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if blocked := checkBlockingDialog(sess); blocked != nil {
		return *blocked
	}
	pageKey := FormatPageID(target, bareID)

	el, errRes := s.lookupElement(pageKey, uid)
	if errRes != nil {
		return *errRes
	}
	if el.BackendDOMNodeID == 0 {
		return tools.ErrorfResult("element %q has no backendDOMNodeId and cannot be clicked", uid)
	}

	_, _ = sess.Call(ctx, "DOM.scrollIntoViewIfNeeded", map[string]any{"backendNodeId": el.BackendDOMNodeID})

	// Prefer realistic Input.dispatchMouseEvent using DOM.getBoxModel center coordinates.
	clicked := false
	if boxRaw, err := sess.Call(ctx, "DOM.getBoxModel", map[string]any{"backendNodeId": el.BackendDOMNodeID}); err == nil {
		var boxResp struct {
			Model struct {
				Content []float64 `json:"content"`
			} `json:"model"`
		}
		if json.Unmarshal(boxRaw, &boxResp) == nil && len(boxResp.Model.Content) >= 8 {
			q := boxResp.Model.Content
			cx := (q[0] + q[2] + q[4] + q[6]) / 4.0
			cy := (q[1] + q[3] + q[5] + q[7]) / 4.0
			clickCount := 1
			if doubleClick {
				clickCount = 2
			}
			for i := 1; i <= clickCount; i++ {
				if _, err := sess.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
					"type":       "mousePressed",
					"x":          cx,
					"y":          cy,
					"button":     "left",
					"clickCount": i,
				}); err != nil {
					return tools.ErrorResult(err.Error())
				}
				if _, err := sess.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
					"type":       "mouseReleased",
					"x":          cx,
					"y":          cy,
					"button":     "left",
					"clickCount": i,
				}); err != nil {
					return tools.ErrorResult(err.Error())
				}
			}
			clicked = true
		}
	}

	if !clicked {
		// Fallback via DOM.resolveNode + Runtime.callFunctionOn.
		objID, err := resolveBackendNode(ctx, sess, el.BackendDOMNodeID)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		fnDecl := `function() { this.click(); }`
		if doubleClick {
			fnDecl = `function() { this.click(); this.dispatchEvent(new MouseEvent('dblclick', {bubbles: true})); }`
		}
		if _, err := sess.Call(ctx, "Runtime.callFunctionOn", map[string]any{
			"objectId":            objID,
			"functionDeclaration": fnDecl,
			"returnByValue":       true,
		}); err != nil {
			return tools.ErrorResult(err.Error())
		}
	}

	s.mgr.InvalidateSnapshot(pageKey)
	out := map[string]any{
		"page_id":        pageKey,
		"browser_target": target,
		"uid":            uid,
		"double_click":   doubleClick,
		"clicked":        true,
	}
	if includeSnapshot {
		if snap, err := s.mgr.CaptureSnapshot(ctx, sess, pageKey, "viewport", "all", false); err == nil {
			text, _, _ := RenderSnapshotSlice(snap, 1, 0, defaultSnapshotMaxChars)
			out["snapshot_id"] = snap.ID
			out["snapshot"] = text
		}
	}
	return tools.OKResult(out)
}

func resolveBackendNode(ctx context.Context, sess *CDPSession, backendID int64) (string, error) {
	raw, err := sess.Call(ctx, "DOM.resolveNode", map[string]any{"backendNodeId": backendID})
	if err != nil {
		return "", err
	}
	var resp struct {
		Object struct {
			ObjectID string `json:"objectId"`
		} `json:"object"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("parse DOM.resolveNode: %w", err)
	}
	if resp.Object.ObjectID == "" {
		return "", errors.New("DOM.resolveNode returned empty objectId")
	}
	return resp.Object.ObjectID, nil
}

func fillElementByBackendID(ctx context.Context, sess *CDPSession, backendID int64, value string) error {
	objID, err := resolveBackendNode(ctx, sess, backendID)
	if err != nil {
		return err
	}
	const fillFn = `function(val) {
		const el = this;
		el.focus();
		const tag = (el.tagName || '').toLowerCase();
		const type = (el.type || '').toLowerCase();
		if (tag === 'input' && (type === 'checkbox' || type === 'radio')) {
			const want = String(val).toLowerCase() === 'true';
			if (el.checked !== want) {
				el.checked = want;
				el.dispatchEvent(new Event('input', {bubbles: true}));
				el.dispatchEvent(new Event('change', {bubbles: true}));
			}
			return true;
		}
		if (tag === 'select') {
			for (const opt of Array.from(el.options || [])) {
				if (opt.value === val || opt.text === val) {
					el.value = opt.value;
					break;
				}
			}
			el.dispatchEvent(new Event('input', {bubbles: true}));
			el.dispatchEvent(new Event('change', {bubbles: true}));
			return true;
		}
		if (el.isContentEditable) {
			el.textContent = val;
			el.dispatchEvent(new Event('input', {bubbles: true}));
			return true;
		}
		el.value = val;
		el.dispatchEvent(new Event('input', {bubbles: true}));
		el.dispatchEvent(new Event('change', {bubbles: true}));
		return true;
	}`
	_, err = sess.Call(ctx, "Runtime.callFunctionOn", map[string]any{
		"objectId":            objID,
		"functionDeclaration": fillFn,
		"arguments":           []map[string]any{{"value": value}},
		"returnByValue":       true,
	})
	return err
}

func (s *Service) handleFill(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	uid := strings.TrimSpace(tools.ArgString(args, "uid", ""))
	if uid == "" {
		return tools.ErrorResult("uid is required")
	}
	if _, ok := args["value"]; !ok {
		return tools.ErrorResult("value is required")
	}
	value := tools.ArgString(args, "value", "")
	pageID := tools.ArgString(args, "page_id", "")
	browserTarget := tools.ArgString(args, "browser_target", "")
	includeSnapshot := tools.ArgBool(args, "include_snapshot", false)

	target, bareID, sess, err := s.mgr.EnsureSession(ctx, browserTarget, pageID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if blocked := checkBlockingDialog(sess); blocked != nil {
		return *blocked
	}
	pageKey := FormatPageID(target, bareID)

	el, errRes := s.lookupElement(pageKey, uid)
	if errRes != nil {
		return *errRes
	}
	if el.BackendDOMNodeID == 0 {
		return tools.ErrorfResult("element %q has no backendDOMNodeId", uid)
	}
	if err := fillElementByBackendID(ctx, sess, el.BackendDOMNodeID, value); err != nil {
		return tools.ErrorResult(err.Error())
	}

	s.mgr.InvalidateSnapshot(pageKey)
	out := map[string]any{
		"page_id":        pageKey,
		"browser_target": target,
		"uid":            uid,
		"filled":         true,
	}
	if includeSnapshot {
		if snap, err := s.mgr.CaptureSnapshot(ctx, sess, pageKey, "viewport", "all", false); err == nil {
			text, _, _ := RenderSnapshotSlice(snap, 1, 0, defaultSnapshotMaxChars)
			out["snapshot_id"] = snap.ID
			out["snapshot"] = text
		}
	}
	return tools.OKResult(out)
}

func (s *Service) handleFillForm(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	rawElems, ok := args["elements"]
	if !ok || rawElems == nil {
		return tools.ErrorResult("elements is required")
	}
	var pairs []struct {
		UID   string `json:"uid"`
		Value string `json:"value"`
	}
	b, err := json.Marshal(rawElems)
	if err != nil || json.Unmarshal(b, &pairs) != nil {
		return tools.ErrorResult("elements must be a list of {\"uid\", \"value\"} objects")
	}
	if len(pairs) == 0 {
		return tools.ErrorResult("elements must not be empty")
	}

	pageID := tools.ArgString(args, "page_id", "")
	browserTarget := tools.ArgString(args, "browser_target", "")
	includeSnapshot := tools.ArgBool(args, "include_snapshot", false)

	target, bareID, sess, err := s.mgr.EnsureSession(ctx, browserTarget, pageID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if blocked := checkBlockingDialog(sess); blocked != nil {
		return *blocked
	}
	pageKey := FormatPageID(target, bareID)

	// Resolve all elements against the current snapshot before mutating.
	resolved := make([]struct {
		uid       string
		backendID int64
		value     string
	}, 0, len(pairs))
	for _, p := range pairs {
		if strings.TrimSpace(p.UID) == "" {
			return tools.ErrorResult("every element in elements must have a non-empty uid")
		}
		el, errRes := s.lookupElement(pageKey, p.UID)
		if errRes != nil {
			return *errRes
		}
		if el.BackendDOMNodeID == 0 {
			return tools.ErrorfResult("element %q has no backendDOMNodeId", p.UID)
		}
		resolved = append(resolved, struct {
			uid       string
			backendID int64
			value     string
		}{uid: p.UID, backendID: el.BackendDOMNodeID, value: p.Value})
	}

	filledUIDs := make([]string, 0, len(resolved))
	for _, item := range resolved {
		if err := fillElementByBackendID(ctx, sess, item.backendID, item.value); err != nil {
			s.mgr.InvalidateSnapshot(pageKey)
			return tools.ErrorfResult("failed filling uid %q: %v", item.uid, err)
		}
		filledUIDs = append(filledUIDs, item.uid)
	}

	s.mgr.InvalidateSnapshot(pageKey)
	out := map[string]any{
		"page_id":        pageKey,
		"browser_target": target,
		"filled_uids":    filledUIDs,
		"count":          len(filledUIDs),
	}
	if includeSnapshot {
		if snap, err := s.mgr.CaptureSnapshot(ctx, sess, pageKey, "viewport", "all", false); err == nil {
			text, _, _ := RenderSnapshotSlice(snap, 1, 0, defaultSnapshotMaxChars)
			out["snapshot_id"] = snap.ID
			out["snapshot"] = text
		}
	}
	return tools.OKResult(out)
}

func (s *Service) handleWaitFor(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	text := tools.ArgString(args, "text", "")
	if strings.TrimSpace(text) == "" {
		return tools.ErrorResult("text is required")
	}
	timeoutMS := tools.ArgInt(args, "timeout_ms", defaultWaitMS)
	if timeoutMS <= 0 {
		timeoutMS = defaultWaitMS
	}
	if timeoutMS > maxWaitTimeoutMS {
		timeoutMS = maxWaitTimeoutMS
	}

	pageID := tools.ArgString(args, "page_id", "")
	browserTarget := tools.ArgString(args, "browser_target", "")

	target, bareID, sess, err := s.mgr.EnsureSession(ctx, browserTarget, pageID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	pageKey := FormatPageID(target, bareID)

	deadline := time.Now().Add(time.Duration(timeoutMS) * time.Millisecond)
	expr := fmt.Sprintf(`Boolean(document.body && (document.body.innerText || document.body.textContent || "").includes(%q))`, text)

	for {
		if blocked := checkBlockingDialog(sess); blocked != nil {
			return *blocked
		}
		raw, err := sess.Call(ctx, "Runtime.evaluate", map[string]any{
			"expression":    expr,
			"returnByValue": true,
		})
		if err == nil {
			var resp struct {
				Result struct {
					Value bool `json:"value"`
				} `json:"result"`
			}
			if json.Unmarshal(raw, &resp) == nil && resp.Result.Value {
				return tools.OKResult(map[string]any{
					"page_id":        pageKey,
					"browser_target": target,
					"text":           text,
					"found":          true,
					"timeout_ms":     timeoutMS,
				})
			}
		}

		remaining := time.Until(deadline)
		if remaining <= 0 {
			return tools.ErrorfResult("timed out after %dms waiting for text %q", timeoutMS, text)
		}
		sleepDur := 150 * time.Millisecond
		if remaining < sleepDur {
			sleepDur = remaining
		}
		select {
		case <-ctx.Done():
			return tools.ErrorResult(ctx.Err().Error())
		case <-time.After(sleepDur):
		}
	}
}

func (s *Service) handleDialog(ctx context.Context, _ *tools.ExecContext, args map[string]any) tools.ToolResult {
	action := strings.ToLower(strings.TrimSpace(tools.ArgString(args, "action", "")))
	if action != "accept" && action != "dismiss" {
		return tools.ErrorfResult("action must be \"accept\" or \"dismiss\", got %q", action)
	}
	promptText := tools.ArgString(args, "prompt_text", "")
	pageID := tools.ArgString(args, "page_id", "")
	browserTarget := tools.ArgString(args, "browser_target", "")

	target, bareID, sess, err := s.mgr.EnsureSession(ctx, browserTarget, pageID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	pageKey := FormatPageID(target, bareID)

	params := map[string]any{
		"accept": action == "accept",
	}
	if action == "accept" && promptText != "" {
		params["promptText"] = promptText
	}
	if _, err := sess.Call(ctx, "Page.handleJavaScriptDialog", params); err != nil {
		return tools.ErrorResult(err.Error())
	}
	sess.ClearPendingDialog()
	s.mgr.InvalidateSnapshot(pageKey)

	return tools.OKResult(map[string]any{
		"page_id":        pageKey,
		"browser_target": target,
		"action":         action,
		"handled":        true,
	})
}

func (s *Service) handleEvaluateScript(ctx context.Context, ectx *tools.ExecContext, args map[string]any) tools.ToolResult {
	fnSrc := strings.TrimSpace(tools.ArgString(args, "function", ""))
	if fnSrc == "" {
		return tools.ErrorResult("function is required")
	}
	strArgs, _ := tools.ArgStringSlice(args, "args")
	pageID := tools.ArgString(args, "page_id", "")
	browserTarget := tools.ArgString(args, "browser_target", "")

	// Destructive op (gate: browser_script_tools) requires explicit approval via ectx.Approve.
	if ectx == nil || ectx.Approve == nil {
		return tools.ErrorResult("browser_evaluate_script requires user approval (\"Allow Gemini to run scripts on pages\" is not enabled)")
	}
	approved, err := ectx.Approve(ctx, tools.ApprovalRequest{
		ToolName: "browser_evaluate_script",
		Kind:     "browser_script_tools",
		Intent:   tools.ArgString(args, "phase", "Run JavaScript on browser page"),
		Summary:  "Execute JavaScript function in browser tab",
		Details: map[string]any{
			"function":       fnSrc,
			"args":           strArgs,
			"page_id":        pageID,
			"browser_target": browserTarget,
		},
	})
	if err != nil {
		return tools.ErrorfResult("approval check failed: %v", err)
	}
	if !approved {
		return tools.ErrorResult("user denied permission to run browser_evaluate_script")
	}

	target, bareID, sess, err := s.mgr.EnsureSession(ctx, browserTarget, pageID)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if blocked := checkBlockingDialog(sess); blocked != nil {
		return *blocked
	}
	pageKey := FormatPageID(target, bareID)

	argsJSON, _ := json.Marshal(strArgs)
	if strArgs == nil {
		argsJSON = []byte("[]")
	}
	expr := fmt.Sprintf("((%s)(...%s))", fnSrc, string(argsJSON))

	raw, err := sess.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"awaitPromise":  true,
		"returnByValue": true,
	})
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	var resp struct {
		Result struct {
			Type        string `json:"type"`
			Value       any    `json:"value"`
			Description string `json:"description"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return tools.ErrorfResult("parse Runtime.evaluate: %v", err)
	}
	if resp.ExceptionDetails != nil {
		msg := resp.ExceptionDetails.Text
		if resp.ExceptionDetails.Exception != nil && resp.ExceptionDetails.Exception.Description != "" {
			msg = resp.ExceptionDetails.Exception.Description
		}
		return tools.ErrorfResult("script exception: %s", msg)
	}

	s.mgr.InvalidateSnapshot(pageKey)
	return tools.OKResult(map[string]any{
		"page_id":        pageKey,
		"browser_target": target,
		"result":         resp.Result.Value,
	})
}
