package tools

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SkillMeta holds parsed skill metadata and instructions.
type SkillMeta struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
	Content     string `json:"content,omitempty"`
}

// SkillStore reads local skills from ~/.gemini/skills (or a configured directory).
type SkillStore struct {
	Dir string
}

// DefaultSkillsDir returns ~/.gemini/skills.
func DefaultSkillsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".", ".gemini", "skills")
	}
	return filepath.Join(home, ".gemini", "skills")
}

// NewSkillStore creates a SkillStore rooted at dir (defaults to ~/.gemini/skills).
func NewSkillStore(dir string) *SkillStore {
	if dir == "" {
		dir = DefaultSkillsDir()
	}
	return &SkillStore{Dir: dir}
}

func parseSkillFrontmatter(fallbackName, content string) (name, desc string) {
	name = fallbackName
	trimmed := strings.TrimSpace(content)
	if !strings.HasPrefix(trimmed, "---") {
		return name, ""
	}
	rest := strings.TrimPrefix(trimmed, "---")
	rest = strings.TrimLeft(rest, "\r\n")
	endIdx := strings.Index(rest, "\n---")
	if endIdx < 0 {
		return name, ""
	}
	fm := rest[:endIdx]
	for _, line := range strings.Split(fm, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.Trim(strings.TrimSpace(v), `"'`)
		switch key {
		case "name":
			if val != "" {
				name = val
			}
		case "description":
			desc = val
		}
	}
	return name, desc
}

// List scans the skills directory and returns metadata for all discovered skills.
func (ss *SkillStore) List() ([]SkillMeta, error) {
	entries, err := os.ReadDir(ss.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []SkillMeta{}, nil
		}
		return nil, err
	}

	var skills []SkillMeta
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skillFile := filepath.Join(ss.Dir, entry.Name(), "SKILL.md")
		data, err := os.ReadFile(skillFile)
		if err != nil {
			continue
		}
		name, desc := parseSkillFrontmatter(entry.Name(), string(data))
		skills = append(skills, SkillMeta{
			Name:        name,
			Description: desc,
			Path:        skillFile,
		})
	}
	sort.Slice(skills, func(i, j int) bool {
		return skills[i].Name < skills[j].Name
	})
	return skills, nil
}

// Lookup finds a single skill by name (matching frontmatter name or folder name) and loads its full content.
func (ss *SkillStore) Lookup(name string) (SkillMeta, bool) {
	target := strings.TrimSpace(name)
	if target == "" {
		return SkillMeta{}, false
	}
	entries, err := os.ReadDir(ss.Dir)
	if err != nil {
		return SkillMeta{}, false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		skillFile := filepath.Join(ss.Dir, entry.Name(), "SKILL.md")
		data, err := os.ReadFile(skillFile)
		if err != nil {
			continue
		}
		content := string(data)
		fmName, desc := parseSkillFrontmatter(entry.Name(), content)
		if strings.EqualFold(fmName, target) || strings.EqualFold(entry.Name(), target) {
			return SkillMeta{
				Name:        fmName,
				Description: desc,
				Path:        skillFile,
				Content:     content,
			}, true
		}
	}
	return SkillMeta{}, false
}

// HandleListSkills implements list_skills.
func (ss *SkillStore) HandleListSkills(_ context.Context, _ *ExecContext, _ map[string]any) ToolResult {
	skills, err := ss.List()
	if err != nil {
		return ErrorfResult("list_skills failed: %v", err)
	}
	return OKResult(map[string]any{
		"skills": skills,
		"count":  len(skills),
	})
}

// HandleLookupSkill implements lookup_skill.
func (ss *SkillStore) HandleLookupSkill(_ context.Context, _ *ExecContext, args map[string]any) ToolResult {
	name := ArgString(args, "Name", "")
	if name == "" {
		name = ArgString(args, "name", "")
	}
	if name == "" {
		return ErrorResult("Name is required")
	}
	skill, ok := ss.Lookup(name)
	if !ok {
		return ErrorfResult("skill not found: %s", name)
	}
	return OKResult(map[string]any{
		"name":        skill.Name,
		"description": skill.Description,
		"path":        skill.Path,
		"content":     skill.Content,
	})
}

// HandleLookupSkills implements lookup_skills.
func (ss *SkillStore) HandleLookupSkills(_ context.Context, _ *ExecContext, args map[string]any) ToolResult {
	names, ok := ArgStringSlice(args, "Names")
	if !ok {
		names, ok = ArgStringSlice(args, "names")
	}
	if !ok || len(names) == 0 {
		return ErrorResult("Names is required")
	}
	found := make([]SkillMeta, 0, len(names))
	missing := make([]string, 0)
	for _, n := range names {
		if skill, exists := ss.Lookup(n); exists {
			found = append(found, skill)
		} else {
			missing = append(missing, n)
		}
	}
	return OKResult(map[string]any{
		"skills":  found,
		"missing": missing,
	})
}
