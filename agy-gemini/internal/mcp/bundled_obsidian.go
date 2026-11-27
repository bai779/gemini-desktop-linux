package mcp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"agy-gemini/internal/tools"
)

var (
	wikiLinkRE = regexp.MustCompile(`\[\[([^\]|#]+)(?:#[^\]|]*)?(?:\|[^\]]*)?\]\]`)
	mdLinkRE   = regexp.MustCompile(`\[[^\]]*\]\(([^)]+\.md)\)`)
	inlineTagRE = regexp.MustCompile(`(?:^|[\s(])#([A-Za-z0-9_/-]+)`)
)

// ObsidianServer is the built-in Linux Obsidian vault MCP server (all 15 ops), scoped to connected folders.
type ObsidianServer struct{}

// NewObsidianServer constructs a built-in ObsidianServer.
func NewObsidianServer() *ObsidianServer { return &ObsidianServer{} }

func (o *ObsidianServer) Name() string { return "obsidian" }
func (o *ObsidianServer) Close() error { return nil }

func (o *ObsidianServer) ListTools(_ context.Context) ([]MCPToolSpec, error) {
	vp := map[string]any{"type": "string", "description": "Absolute path to the Obsidian vault inside a connected folder."}
	np := map[string]any{"type": "string", "description": "Note path relative to vault root."}
	return []MCPToolSpec{
		{Name: "obsidian_init_vault", Description: "Initialize an Obsidian vault directory.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp}, "required": []any{"vault_path"}}},
		{Name: "obsidian_read_note", Description: "Read a note and extract frontmatter, tags, and outgoing links.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "note_path": np}, "required": []any{"vault_path", "note_path"}}},
		{Name: "obsidian_create_note", Description: "Create a new markdown note.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "note_path": np, "content": map[string]any{"type": "string"}, "overwrite": map[string]any{"type": "boolean"}, "tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}, "required": []any{"vault_path", "note_path", "content"}}},
		{Name: "obsidian_append_note", Description: "Append text to an existing note.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "note_path": np, "content": map[string]any{"type": "string"}}, "required": []any{"vault_path", "note_path", "content"}}},
		{Name: "obsidian_patch_note", Description: "Patch exact text or content under a heading in an existing note.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "note_path": np, "target": map[string]any{"type": "string"}, "replacement": map[string]any{"type": "string"}, "heading": map[string]any{"type": "string"}}, "required": []any{"vault_path", "note_path", "replacement"}}},
		{Name: "obsidian_delete_note", Description: "Delete a note from the vault.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "note_path": np}, "required": []any{"vault_path", "note_path"}}},
		{Name: "obsidian_move_note", Description: "Move or rename a note and optionally update wikilinks.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "source_path": np, "dest_path": np, "update_links": map[string]any{"type": "boolean"}}, "required": []any{"vault_path", "source_path", "dest_path"}}},
		{Name: "obsidian_manage_tags", Description: "Add or remove YAML frontmatter tags on a note.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "note_path": np, "add": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "remove": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}, "required": []any{"vault_path", "note_path"}}},
		{Name: "obsidian_search_notes", Description: "Search notes by query text or tag.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "query": map[string]any{"type": "string"}, "tag": map[string]any{"type": "string"}, "limit": map[string]any{"type": "integer"}}, "required": []any{"vault_path"}}},
		{Name: "obsidian_list_notes", Description: "List markdown notes in the vault or a subfolder.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "folder": map[string]any{"type": "string"}, "recursive": map[string]any{"type": "boolean"}}, "required": []any{"vault_path"}}},
		{Name: "obsidian_list_tags", Description: "List all tags used across the vault with counts.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp}, "required": []any{"vault_path"}}},
		{Name: "obsidian_get_backlinks", Description: "Find notes linking to a target note.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "note_path": np}, "required": []any{"vault_path", "note_path"}}},
		{Name: "obsidian_get_outgoing_links", Description: "Extract all outgoing wikilinks and markdown links from a note.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "note_path": np}, "required": []any{"vault_path", "note_path"}}},
		{Name: "obsidian_create_directory", Description: "Create a subdirectory inside the vault.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp, "dir_path": map[string]any{"type": "string"}}, "required": []any{"vault_path", "dir_path"}}},
		{Name: "obsidian_get_rules", Description: "Read vault conventions/rules (RULES.md, .obsidian/rules.md, or AGENTS.md).", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"vault_path": vp}, "required": []any{"vault_path"}}},
	}, nil
}

func authorizeVault(ectx *tools.ExecContext, rawVault string) (string, error) {
	if rawVault == "" {
		return "", errors.New("vault_path is required")
	}
	if ectx == nil || ectx.Folders == nil {
		return "", errors.New("connected folder store is required for obsidian operations")
	}
	return ectx.Folders.AuthorizePath(ectx.ConversationID, rawVault, ectx.AgentHome, ectx.WorkspaceDir)
}

func resolveVaultPath(vaultDir, rel string, ensureMD bool) (string, string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", "", errors.New("relative path is required")
	}
	if tools.HasTraversal(rel) || filepath.IsAbs(rel) {
		return "", "", fmt.Errorf("invalid relative vault path: %s", rel)
	}
	if ensureMD && !strings.HasSuffix(strings.ToLower(rel), ".md") {
		rel += ".md"
	}
	full := filepath.Join(vaultDir, filepath.FromSlash(rel))
	resolved, err := tools.ResolveCanonical(full)
	if err != nil {
		return "", "", err
	}
	if !tools.IsWithin(resolved, vaultDir) {
		return "", "", fmt.Errorf("path escapes vault boundary: %s", rel)
	}
	cleanRel, err := filepath.Rel(vaultDir, resolved)
	if err != nil {
		return "", "", err
	}
	return resolved, filepath.ToSlash(cleanRel), nil
}

func extractNoteTags(content string) []string {
	seen := map[string]struct{}{}
	fm, body := splitFrontmatter(content)
	for _, t := range parseFrontmatterTags(fm) {
		seen[t] = struct{}{}
	}
	for _, m := range inlineTagRE.FindAllStringSubmatch(body, -1) {
		if len(m) >= 2 && m[1] != "" {
			seen[m[1]] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for t := range seen {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

func splitFrontmatter(content string) (string, string) {
	if !strings.HasPrefix(content, "---\n") && !strings.HasPrefix(content, "---\r\n") {
		return "", content
	}
	rest := strings.TrimPrefix(content, "---")
	rest = strings.TrimLeft(rest, "\r\n")
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return "", content
	}
	fm := rest[:idx]
	after := rest[idx+4:]
	after = strings.TrimLeft(after, "\r\n")
	return fm, after
}

func parseFrontmatterTags(fm string) []string {
	if fm == "" {
		return nil
	}
	var tags []string
	lines := strings.Split(fm, "\n")
	inTagsList := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "tags:") {
			inTagsList = false
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "tags:"))
			if val == "" {
				inTagsList = true
				continue
			}
			val = strings.Trim(val, "[]")
			for _, part := range strings.Split(val, ",") {
				t := strings.Trim(strings.TrimSpace(part), `"'#`)
				if t != "" {
					tags = append(tags, t)
				}
			}
			continue
		}
		if inTagsList {
			if strings.HasPrefix(trimmed, "- ") {
				t := strings.Trim(strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")), `"'#`)
				if t != "" {
					tags = append(tags, t)
				}
			} else if trimmed != "" {
				inTagsList = false
			}
		}
	}
	return tags
}

func setFrontmatterTags(content string, newTags []string) string {
	fm, body := splitFrontmatter(content)
	sort.Strings(newTags)
	var keptLines []string
	if fm != "" {
		lines := strings.Split(fm, "\n")
		skipList := false
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "tags:") {
				skipList = strings.TrimSpace(strings.TrimPrefix(trimmed, "tags:")) == ""
				continue
			}
			if skipList {
				if strings.HasPrefix(trimmed, "- ") {
					continue
				}
				skipList = false
			}
			if trimmed != "" {
				keptLines = append(keptLines, line)
			}
		}
	}
	if len(newTags) > 0 {
		keptLines = append(keptLines, "tags:")
		for _, t := range newTags {
			keptLines = append(keptLines, "  - "+t)
		}
	}
	if len(keptLines) == 0 {
		return body
	}
	return "---\n" + strings.Join(keptLines, "\n") + "\n---\n" + body
}

func extractOutgoingLinks(content string) []string {
	seen := map[string]struct{}{}
	for _, m := range wikiLinkRE.FindAllStringSubmatch(content, -1) {
		if len(m) >= 2 && strings.TrimSpace(m[1]) != "" {
			seen[strings.TrimSpace(m[1])] = struct{}{}
		}
	}
	for _, m := range mdLinkRE.FindAllStringSubmatch(content, -1) {
		if len(m) >= 2 && strings.TrimSpace(m[1]) != "" {
			seen[strings.TrimSpace(m[1])] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for l := range seen {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

func walkVaultNotes(vaultDir string) ([]string, error) {
	var notes []string
	err := filepath.WalkDir(vaultDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			rel, err := filepath.Rel(vaultDir, path)
			if err == nil {
				notes = append(notes, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	sort.Strings(notes)
	return notes, err
}

func (o *ObsidianServer) CallTool(_ context.Context, ectx *tools.ExecContext, name string, args map[string]any) tools.ToolResult {
	vaultDir, err := authorizeVault(ectx, tools.ArgString(args, "vault_path", ""))
	if err != nil {
		return tools.ErrorResult(err.Error())
	}

	switch name {
	case "obsidian_init_vault":
		if err := os.MkdirAll(filepath.Join(vaultDir, ".obsidian"), 0o755); err != nil {
			return tools.ErrorfResult("init vault: %v", err)
		}
		appCfg := filepath.Join(vaultDir, ".obsidian", "app.json")
		if _, err := os.Stat(appCfg); errors.Is(err, os.ErrNotExist) {
			_ = os.WriteFile(appCfg, []byte("{}\n"), 0o644)
		}
		return tools.OKResult(map[string]any{"vault_path": vaultDir, "initialized": true})

	case "obsidian_read_note":
		full, rel, err := resolveVaultPath(vaultDir, tools.ArgString(args, "note_path", ""), true)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return tools.ErrorfResult("read note %s: %v", rel, err)
		}
		content := string(data)
		return tools.OKResult(map[string]any{
			"note_path": rel,
			"content":   content,
			"tags":      extractNoteTags(content),
			"links":     extractOutgoingLinks(content),
		})

	case "obsidian_create_note":
		full, rel, err := resolveVaultPath(vaultDir, tools.ArgString(args, "note_path", ""), true)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		overwrite := tools.ArgBool(args, "overwrite", false)
		if _, err := os.Stat(full); err == nil && !overwrite {
			return tools.ErrorfResult("note already exists: %s", rel)
		}
		content := tools.ArgString(args, "content", "")
		if tags, ok := tools.ArgStringSlice(args, "tags"); ok && len(tags) > 0 {
			content = setFrontmatterTags(content, tags)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return tools.ErrorfResult("create note dir: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return tools.ErrorfResult("write note: %v", err)
		}
		return tools.OKResult(map[string]any{"note_path": rel, "bytes": len(content)})

	case "obsidian_append_note":
		full, rel, err := resolveVaultPath(vaultDir, tools.ArgString(args, "note_path", ""), true)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		existing, err := os.ReadFile(full)
		if err != nil {
			return tools.ErrorfResult("read note %s: %v", rel, err)
		}
		appendText := tools.ArgString(args, "content", "")
		sep := ""
		if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") && !strings.HasPrefix(appendText, "\n") {
			sep = "\n"
		}
		updated := string(existing) + sep + appendText
		if err := os.WriteFile(full, []byte(updated), 0o644); err != nil {
			return tools.ErrorfResult("append note: %v", err)
		}
		return tools.OKResult(map[string]any{"note_path": rel, "bytes": len(updated)})

	case "obsidian_patch_note":
		full, rel, err := resolveVaultPath(vaultDir, tools.ArgString(args, "note_path", ""), true)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return tools.ErrorfResult("read note %s: %v", rel, err)
		}
		content := string(data)
		target := tools.ArgString(args, "target", "")
		replacement := tools.ArgString(args, "replacement", "")
		heading := strings.TrimSpace(tools.ArgString(args, "heading", ""))

		var updated string
		if target != "" {
			if !strings.Contains(content, target) {
				return tools.ErrorfResult("target text not found in %s", rel)
			}
			updated = strings.Replace(content, target, replacement, 1)
		} else if heading != "" {
			lines := strings.Split(content, "\n")
			foundIdx := -1
			for i, l := range lines {
				if strings.TrimSpace(strings.TrimLeft(l, "#")) == strings.TrimSpace(strings.TrimLeft(heading, "#")) && strings.HasPrefix(strings.TrimSpace(l), "#") {
					foundIdx = i
					break
				}
			}
			if foundIdx < 0 {
				return tools.ErrorfResult("heading %q not found in %s", heading, rel)
			}
			lines = append(lines[:foundIdx+1], append([]string{replacement}, lines[foundIdx+1:]...)...)
			updated = strings.Join(lines, "\n")
		} else {
			return tools.ErrorResult("either target or heading must be specified for obsidian_patch_note")
		}
		if err := os.WriteFile(full, []byte(updated), 0o644); err != nil {
			return tools.ErrorfResult("patch note: %v", err)
		}
		return tools.OKResult(map[string]any{"note_path": rel, "patched": true})

	case "obsidian_delete_note":
		full, rel, err := resolveVaultPath(vaultDir, tools.ArgString(args, "note_path", ""), true)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		if err := os.Remove(full); err != nil {
			return tools.ErrorfResult("delete note %s: %v", rel, err)
		}
		return tools.OKResult(map[string]any{"deleted": rel})

	case "obsidian_move_note":
		srcFull, srcRel, err := resolveVaultPath(vaultDir, tools.ArgString(args, "source_path", ""), true)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		dstFull, dstRel, err := resolveVaultPath(vaultDir, tools.ArgString(args, "dest_path", ""), true)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		if err := os.MkdirAll(filepath.Dir(dstFull), 0o755); err != nil {
			return tools.ErrorfResult("create dest dir: %v", err)
		}
		if err := os.Rename(srcFull, dstFull); err != nil {
			return tools.ErrorfResult("move note: %v", err)
		}
		updatedFiles := 0
		if tools.ArgBool(args, "update_links", true) {
			oldStem := strings.TrimSuffix(filepath.Base(srcRel), ".md")
			newStem := strings.TrimSuffix(filepath.Base(dstRel), ".md")
			if oldStem != newStem {
				notes, _ := walkVaultNotes(vaultDir)
				for _, n := range notes {
					p := filepath.Join(vaultDir, filepath.FromSlash(n))
					b, err := os.ReadFile(p)
					if err != nil {
						continue
					}
					s := string(b)
					ns := strings.ReplaceAll(s, "[["+oldStem+"]]", "[["+newStem+"]]")
					ns = strings.ReplaceAll(ns, "[["+oldStem+"|", "[["+newStem+"|")
					if ns != s {
						_ = os.WriteFile(p, []byte(ns), 0o644)
						updatedFiles++
					}
				}
			}
		}
		return tools.OKResult(map[string]any{
			"source":        srcRel,
			"destination":   dstRel,
			"links_updated": updatedFiles,
		})

	case "obsidian_manage_tags":
		full, rel, err := resolveVaultPath(vaultDir, tools.ArgString(args, "note_path", ""), true)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return tools.ErrorfResult("read note %s: %v", rel, err)
		}
		fm, _ := splitFrontmatter(string(data))
		tagSet := map[string]struct{}{}
		for _, t := range parseFrontmatterTags(fm) {
			tagSet[t] = struct{}{}
		}
		if addTags, ok := tools.ArgStringSlice(args, "add"); ok {
			for _, t := range addTags {
				t = strings.TrimLeft(strings.TrimSpace(t), "#")
				if t != "" {
					tagSet[t] = struct{}{}
				}
			}
		}
		if remTags, ok := tools.ArgStringSlice(args, "remove"); ok {
			for _, t := range remTags {
				delete(tagSet, strings.TrimLeft(strings.TrimSpace(t), "#"))
			}
		}
		finalTags := make([]string, 0, len(tagSet))
		for t := range tagSet {
			finalTags = append(finalTags, t)
		}
		sort.Strings(finalTags)
		updated := setFrontmatterTags(string(data), finalTags)
		if err := os.WriteFile(full, []byte(updated), 0o644); err != nil {
			return tools.ErrorfResult("write note: %v", err)
		}
		return tools.OKResult(map[string]any{"note_path": rel, "tags": finalTags})

	case "obsidian_search_notes":
		query := strings.ToLower(strings.TrimSpace(tools.ArgString(args, "query", "")))
		tagFilter := strings.TrimLeft(strings.TrimSpace(tools.ArgString(args, "tag", "")), "#")
		limit := tools.ArgInt(args, "limit", 50)
		if limit <= 0 {
			limit = 50
		}
		notes, err := walkVaultNotes(vaultDir)
		if err != nil {
			return tools.ErrorfResult("search vault: %v", err)
		}
		results := make([]map[string]any, 0)
		for _, rel := range notes {
			if len(results) >= limit {
				break
			}
			b, err := os.ReadFile(filepath.Join(vaultDir, filepath.FromSlash(rel)))
			if err != nil {
				continue
			}
			content := string(b)
			tags := extractNoteTags(content)
			if tagFilter != "" {
				hasTag := false
				for _, t := range tags {
					if strings.EqualFold(t, tagFilter) {
						hasTag = true
						break
					}
				}
				if !hasTag {
					continue
				}
			}
			if query != "" && !strings.Contains(strings.ToLower(rel), query) && !strings.Contains(strings.ToLower(content), query) {
				continue
			}
			results = append(results, map[string]any{
				"note_path": rel,
				"tags":      tags,
			})
		}
		return tools.OKResult(map[string]any{"matches": results, "count": len(results)})

	case "obsidian_list_notes":
		folder := strings.TrimSpace(tools.ArgString(args, "folder", ""))
		recursive := tools.ArgBool(args, "recursive", true)
		baseDir := vaultDir
		if folder != "" {
			resolved, _, err := resolveVaultPath(vaultDir, folder, false)
			if err != nil {
				return tools.ErrorResult(err.Error())
			}
			baseDir = resolved
		}
		var notes []string
		if !recursive {
			entries, err := os.ReadDir(baseDir)
			if err != nil {
				return tools.ErrorfResult("list notes: %v", err)
			}
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
					rel, _ := filepath.Rel(vaultDir, filepath.Join(baseDir, e.Name()))
					notes = append(notes, filepath.ToSlash(rel))
				}
			}
			sort.Strings(notes)
		} else {
			all, err := walkVaultNotes(baseDir)
			if err != nil {
				return tools.ErrorfResult("list notes: %v", err)
			}
			for _, n := range all {
				full := filepath.Join(baseDir, filepath.FromSlash(n))
				rel, _ := filepath.Rel(vaultDir, full)
				notes = append(notes, filepath.ToSlash(rel))
			}
		}
		return tools.OKResult(map[string]any{"notes": notes, "count": len(notes)})

	case "obsidian_list_tags":
		notes, err := walkVaultNotes(vaultDir)
		if err != nil {
			return tools.ErrorfResult("list tags: %v", err)
		}
		counts := map[string]int{}
		for _, rel := range notes {
			b, err := os.ReadFile(filepath.Join(vaultDir, filepath.FromSlash(rel)))
			if err != nil {
				continue
			}
			for _, t := range extractNoteTags(string(b)) {
				counts[t]++
			}
		}
		return tools.OKResult(map[string]any{"tags": counts, "count": len(counts)})

	case "obsidian_get_backlinks":
		_, rel, err := resolveVaultPath(vaultDir, tools.ArgString(args, "note_path", ""), true)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		stem := strings.TrimSuffix(filepath.Base(rel), ".md")
		relNoExt := strings.TrimSuffix(rel, ".md")
		notes, err := walkVaultNotes(vaultDir)
		if err != nil {
			return tools.ErrorfResult("scan backlinks: %v", err)
		}
		backlinks := make([]string, 0)
		for _, other := range notes {
			if other == rel {
				continue
			}
			b, err := os.ReadFile(filepath.Join(vaultDir, filepath.FromSlash(other)))
			if err != nil {
				continue
			}
			for _, link := range extractOutgoingLinks(string(b)) {
				norm := strings.TrimSuffix(link, ".md")
				if strings.EqualFold(norm, stem) || strings.EqualFold(norm, relNoExt) {
					backlinks = append(backlinks, other)
					break
				}
			}
		}
		return tools.OKResult(map[string]any{"note_path": rel, "backlinks": backlinks, "count": len(backlinks)})

	case "obsidian_get_outgoing_links":
		full, rel, err := resolveVaultPath(vaultDir, tools.ArgString(args, "note_path", ""), true)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return tools.ErrorfResult("read note %s: %v", rel, err)
		}
		links := extractOutgoingLinks(string(data))
		return tools.OKResult(map[string]any{"note_path": rel, "links": links, "count": len(links)})

	case "obsidian_create_directory":
		full, rel, err := resolveVaultPath(vaultDir, tools.ArgString(args, "dir_path", ""), false)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		if err := os.MkdirAll(full, 0o755); err != nil {
			return tools.ErrorfResult("create directory: %v", err)
		}
		return tools.OKResult(map[string]any{"dir_path": rel, "created": true})

	case "obsidian_get_rules":
		candidates := []string{"RULES.md", ".obsidian/rules.md", "AGENTS.md"}
		for _, c := range candidates {
			p := filepath.Join(vaultDir, filepath.FromSlash(c))
			if b, err := os.ReadFile(p); err == nil {
				return tools.OKResult(map[string]any{
					"vault_path": vaultDir,
					"source":     c,
					"rules":      string(b),
				})
			}
		}
		return tools.OKResult(map[string]any{
			"vault_path": vaultDir,
			"source":     "",
			"rules":      "",
		})

	default:
		return tools.ErrorfResult("unknown obsidian tool: %s", name)
	}
}
