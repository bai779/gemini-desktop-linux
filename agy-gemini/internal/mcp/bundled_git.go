package mcp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"agy-gemini/internal/tools"
)

// GitServer is the built-in Linux git MCP server (all 13 ops), scoped to connected folders.
type GitServer struct{}

// NewGitServer constructs a built-in GitServer.
func NewGitServer() *GitServer { return &GitServer{} }

func (g *GitServer) Name() string { return "git" }
func (g *GitServer) Close() error { return nil }

func (g *GitServer) ListTools(_ context.Context) ([]MCPToolSpec, error) {
	repoProp := map[string]any{
		"type":        "string",
		"description": "Absolute path to the git repository inside a connected folder.",
	}
	return []MCPToolSpec{
		{
			Name:        "git_list_repos",
			Description: "Discover git repositories inside connected folders.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"root": map[string]any{"type": "string", "description": "Optional connected root folder to scan."},
				},
			},
		},
		{
			Name:        "git_status",
			Description: "Show working tree status and branch info.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"repo_path": repoProp},
				"required":   []any{"repo_path"},
			},
		},
		{
			Name:        "git_diff",
			Description: "Show unstaged, staged, or ref diff for a repository.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path": repoProp,
					"staged":    map[string]any{"type": "boolean"},
					"ref":       map[string]any{"type": "string"},
					"path":      map[string]any{"type": "string"},
				},
				"required": []any{"repo_path"},
			},
		},
		{
			Name:        "git_log",
			Description: "Show commit history.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path": repoProp,
					"limit":     map[string]any{"type": "integer"},
					"branch":    map[string]any{"type": "string"},
					"path":      map[string]any{"type": "string"},
				},
				"required": []any{"repo_path"},
			},
		},
		{
			Name:        "git_show",
			Description: "Show details and diff for a specific commit/object ref.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path": repoProp,
					"ref":       map[string]any{"type": "string"},
					"stat_only": map[string]any{"type": "boolean"},
				},
				"required": []any{"repo_path", "ref"},
			},
		},
		{
			Name:        "git_add",
			Description: "Stage files for commit.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path": repoProp,
					"paths":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"all":       map[string]any{"type": "boolean"},
				},
				"required": []any{"repo_path"},
			},
		},
		{
			Name:        "git_commit",
			Description: "Create a commit with staged changes.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path": repoProp,
					"message":   map[string]any{"type": "string"},
					"amend":     map[string]any{"type": "boolean"},
				},
				"required": []any{"repo_path", "message"},
			},
		},
		{
			Name:        "git_branch",
			Description: "List, create, or delete git branches.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path":   repoProp,
					"action":      map[string]any{"type": "string", "enum": []any{"list", "create", "delete"}},
					"name":        map[string]any{"type": "string"},
					"start_point": map[string]any{"type": "string"},
					"force":       map[string]any{"type": "boolean"},
				},
				"required": []any{"repo_path"},
			},
		},
		{
			Name:        "git_checkout",
			Description: "Switch branches or restore working tree files.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path": repoProp,
					"target":    map[string]any{"type": "string"},
					"create":    map[string]any{"type": "boolean"},
				},
				"required": []any{"repo_path", "target"},
			},
		},
		{
			Name:        "git_stash",
			Description: "List, push, pop, apply, or drop stashes.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path": repoProp,
					"action":    map[string]any{"type": "string", "enum": []any{"list", "push", "pop", "apply", "drop"}},
					"message":   map[string]any{"type": "string"},
					"index":     map[string]any{"type": "integer"},
				},
				"required": []any{"repo_path"},
			},
		},
		{
			Name:        "git_pull",
			Description: "Fetch and integrate from a remote repository.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path": repoProp,
					"remote":    map[string]any{"type": "string"},
					"branch":    map[string]any{"type": "string"},
					"rebase":    map[string]any{"type": "boolean"},
				},
				"required": []any{"repo_path"},
			},
		},
		{
			Name:        "git_push",
			Description: "Push commits to a remote repository.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path":    repoProp,
					"remote":       map[string]any{"type": "string"},
					"branch":       map[string]any{"type": "string"},
					"set_upstream": map[string]any{"type": "boolean"},
					"force":        map[string]any{"type": "boolean"},
				},
				"required": []any{"repo_path"},
			},
		},
		{
			Name:        "git_init",
			Description: "Initialize a new git repository inside a connected folder.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"repo_path":      repoProp,
					"initial_branch": map[string]any{"type": "string"},
				},
				"required": []any{"repo_path"},
			},
		},
	}, nil
}

func authorizeGitPath(ectx *tools.ExecContext, rawPath string) (string, error) {
	if rawPath == "" {
		return "", errors.New("repo_path is required")
	}
	if ectx == nil || ectx.Folders == nil {
		return "", errors.New("connected folder store is required for git operations")
	}
	return ectx.Folders.AuthorizePath(ectx.ConversationID, rawPath, ectx.AgentHome, ectx.WorkspaceDir)
}

func runGit(ctx context.Context, repoDir string, args ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repoDir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func isSafeGitRef(ref string) bool {
	return ref != "" && !strings.HasPrefix(ref, "-")
}

func isNetworkRemote(ctx context.Context, repoDir, remote string) bool {
	if remote == "" {
		remote = "origin"
	}
	out, _, err := runGit(ctx, repoDir, "remote", "get-url", remote)
	if err != nil {
		return true // unknown remote -> treat conservatively as network
	}
	u := strings.TrimSpace(out)
	if strings.HasPrefix(u, "/") || strings.HasPrefix(u, "file://") || strings.HasPrefix(u, "./") || strings.HasPrefix(u, "../") {
		return false
	}
	return true
}

func (g *GitServer) CallTool(ctx context.Context, ectx *tools.ExecContext, name string, args map[string]any) tools.ToolResult {
	switch name {
	case "git_list_repos":
		return g.listRepos(ctx, ectx, args)
	case "git_init":
		return g.initRepo(ctx, ectx, args)
	}

	rawRepo := tools.ArgString(args, "repo_path", "")
	repoDir, err := authorizeGitPath(ectx, rawRepo)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}

	switch name {
	case "git_status":
		out, stderr, err := runGit(ctx, repoDir, "status", "--porcelain=v1", "-b")
		if err != nil {
			return tools.ErrorfResult("git status failed: %s %v", strings.TrimSpace(stderr), err)
		}
		return tools.OKResult(map[string]any{"repo_path": repoDir, "status": out})

	case "git_diff":
		gArgs := []string{"diff"}
		if tools.ArgBool(args, "staged", false) {
			gArgs = append(gArgs, "--cached")
		}
		if ref := strings.TrimSpace(tools.ArgString(args, "ref", "")); ref != "" {
			if !isSafeGitRef(ref) {
				return tools.ErrorResult("invalid ref")
			}
			gArgs = append(gArgs, ref)
		}
		if p := strings.TrimSpace(tools.ArgString(args, "path", "")); p != "" {
			gArgs = append(gArgs, "--", p)
		}
		out, stderr, err := runGit(ctx, repoDir, gArgs...)
		if err != nil {
			return tools.ErrorfResult("git diff failed: %s %v", strings.TrimSpace(stderr), err)
		}
		return tools.OKResult(map[string]any{"repo_path": repoDir, "diff": out})

	case "git_log":
		limit := tools.ArgInt(args, "limit", 20)
		if limit <= 0 {
			limit = 20
		}
		if limit > 200 {
			limit = 200
		}
		gArgs := []string{"log", "-n", strconv.Itoa(limit), "--pretty=format:%H%x1f%an%x1f%aI%x1f%s"}
		if branch := strings.TrimSpace(tools.ArgString(args, "branch", "")); branch != "" {
			if !isSafeGitRef(branch) {
				return tools.ErrorResult("invalid branch")
			}
			gArgs = append(gArgs, branch)
		}
		if p := strings.TrimSpace(tools.ArgString(args, "path", "")); p != "" {
			gArgs = append(gArgs, "--", p)
		}
		out, stderr, err := runGit(ctx, repoDir, gArgs...)
		if err != nil {
			return tools.ErrorfResult("git log failed: %s %v", strings.TrimSpace(stderr), err)
		}
		commits := make([]map[string]any, 0)
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "\x1f", 4)
			if len(parts) == 4 {
				commits = append(commits, map[string]any{
					"hash":    parts[0],
					"author":  parts[1],
					"date":    parts[2],
					"subject": parts[3],
				})
			}
		}
		return tools.OKResult(map[string]any{"repo_path": repoDir, "commits": commits, "count": len(commits)})

	case "git_show":
		ref := strings.TrimSpace(tools.ArgString(args, "ref", ""))
		if !isSafeGitRef(ref) {
			return tools.ErrorResult("valid ref is required")
		}
		gArgs := []string{"show"}
		if tools.ArgBool(args, "stat_only", false) {
			gArgs = append(gArgs, "--stat")
		}
		gArgs = append(gArgs, ref)
		out, stderr, err := runGit(ctx, repoDir, gArgs...)
		if err != nil {
			return tools.ErrorfResult("git show failed: %s %v", strings.TrimSpace(stderr), err)
		}
		return tools.OKResult(map[string]any{"repo_path": repoDir, "ref": ref, "output": out})

	case "git_add":
		all := tools.ArgBool(args, "all", false)
		paths, hasPaths := tools.ArgStringSlice(args, "paths")
		var gArgs []string
		if all {
			gArgs = []string{"add", "-A"}
		} else if hasPaths && len(paths) > 0 {
			gArgs = append([]string{"add", "--"}, paths...)
		} else {
			return tools.ErrorResult("paths or all=true is required for git_add")
		}
		out, stderr, err := runGit(ctx, repoDir, gArgs...)
		if err != nil {
			return tools.ErrorfResult("git add failed: %s %v", strings.TrimSpace(stderr), err)
		}
		return tools.OKResult(map[string]any{"repo_path": repoDir, "output": out})

	case "git_commit":
		msg := tools.ArgString(args, "message", "")
		if strings.TrimSpace(msg) == "" {
			return tools.ErrorResult("message is required for git_commit")
		}
		gArgs := []string{"commit", "-m", msg}
		if tools.ArgBool(args, "amend", false) {
			gArgs = append(gArgs, "--amend")
		}
		out, stderr, err := runGit(ctx, repoDir, gArgs...)
		if err != nil {
			return tools.ErrorfResult("git commit failed: %s %v", strings.TrimSpace(stderr), err)
		}
		return tools.OKResult(map[string]any{"repo_path": repoDir, "output": out})

	case "git_branch":
		action := strings.ToLower(strings.TrimSpace(tools.ArgString(args, "action", "list")))
		branchName := strings.TrimSpace(tools.ArgString(args, "name", ""))
		switch action {
		case "list", "":
			out, stderr, err := runGit(ctx, repoDir, "branch", "--format=%(HEAD)|%(refname:short)")
			if err != nil {
				return tools.ErrorfResult("git branch list failed: %s %v", strings.TrimSpace(stderr), err)
			}
			branches := make([]map[string]any, 0)
			for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
				if line == "" {
					continue
				}
				head, bname, _ := strings.Cut(line, "|")
				branches = append(branches, map[string]any{
					"name":    bname,
					"current": strings.TrimSpace(head) == "*",
				})
			}
			return tools.OKResult(map[string]any{"repo_path": repoDir, "branches": branches})
		case "create":
			if !isSafeGitRef(branchName) {
				return tools.ErrorResult("valid branch name is required")
			}
			gArgs := []string{"branch", branchName}
			if sp := strings.TrimSpace(tools.ArgString(args, "start_point", "")); sp != "" {
				if !isSafeGitRef(sp) {
					return tools.ErrorResult("invalid start_point")
				}
				gArgs = append(gArgs, sp)
			}
			out, stderr, err := runGit(ctx, repoDir, gArgs...)
			if err != nil {
				return tools.ErrorfResult("git branch create failed: %s %v", strings.TrimSpace(stderr), err)
			}
			return tools.OKResult(map[string]any{"repo_path": repoDir, "created": branchName, "output": out})
		case "delete":
			if !isSafeGitRef(branchName) {
				return tools.ErrorResult("valid branch name is required")
			}
			flag := "-d"
			if tools.ArgBool(args, "force", false) {
				flag = "-D"
			}
			out, stderr, err := runGit(ctx, repoDir, "branch", flag, branchName)
			if err != nil {
				return tools.ErrorfResult("git branch delete failed: %s %v", strings.TrimSpace(stderr), err)
			}
			return tools.OKResult(map[string]any{"repo_path": repoDir, "deleted": branchName, "output": out})
		default:
			return tools.ErrorfResult("unknown git_branch action %q", action)
		}

	case "git_checkout":
		target := strings.TrimSpace(tools.ArgString(args, "target", ""))
		if !isSafeGitRef(target) {
			return tools.ErrorResult("valid target is required for git_checkout")
		}
		gArgs := []string{"checkout"}
		if tools.ArgBool(args, "create", false) {
			gArgs = append(gArgs, "-b")
		}
		gArgs = append(gArgs, target)
		out, stderr, err := runGit(ctx, repoDir, gArgs...)
		if err != nil {
			return tools.ErrorfResult("git checkout failed: %s %v", strings.TrimSpace(stderr), err)
		}
		return tools.OKResult(map[string]any{"repo_path": repoDir, "target": target, "output": out + stderr})

	case "git_stash":
		action := strings.ToLower(strings.TrimSpace(tools.ArgString(args, "action", "list")))
		var gArgs []string
		switch action {
		case "list", "":
			gArgs = []string{"stash", "list"}
		case "push":
			gArgs = []string{"stash", "push"}
			if msg := tools.ArgString(args, "message", ""); msg != "" {
				gArgs = append(gArgs, "-m", msg)
			}
		case "pop", "apply", "drop":
			gArgs = []string{"stash", action}
			if _, ok := args["index"]; ok {
				idx := tools.ArgInt(args, "index", 0)
				gArgs = append(gArgs, fmt.Sprintf("stash@{%d}", idx))
			}
		default:
			return tools.ErrorfResult("unknown git_stash action %q", action)
		}
		out, stderr, err := runGit(ctx, repoDir, gArgs...)
		if err != nil {
			return tools.ErrorfResult("git stash %s failed: %s %v", action, strings.TrimSpace(stderr), err)
		}
		return tools.OKResult(map[string]any{"repo_path": repoDir, "action": action, "output": out})

	case "git_pull":
		remote := strings.TrimSpace(tools.ArgString(args, "remote", ""))
		branch := strings.TrimSpace(tools.ArgString(args, "branch", ""))
		if remote != "" && !isSafeGitRef(remote) {
			return tools.ErrorResult("invalid remote")
		}
		if branch != "" && !isSafeGitRef(branch) {
			return tools.ErrorResult("invalid branch")
		}
		if isNetworkRemote(ctx, repoDir, remote) {
			if ectx == nil || ectx.Approve == nil {
				return tools.ErrorResult("git_pull to network remote denied: approval handler not configured")
			}
			ok, err := ectx.Approve(ctx, tools.ApprovalRequest{
				ToolName: "git_pull",
				Kind:     "network",
				Summary:  fmt.Sprintf("Allow git pull in %s", repoDir),
			})
			if err != nil || !ok {
				return tools.ErrorResult("git_pull denied by user")
			}
		}
		gArgs := []string{"pull"}
		if tools.ArgBool(args, "rebase", false) {
			gArgs = append(gArgs, "--rebase")
		}
		if remote != "" {
			gArgs = append(gArgs, remote)
		}
		if branch != "" {
			gArgs = append(gArgs, branch)
		}
		out, stderr, err := runGit(ctx, repoDir, gArgs...)
		if err != nil {
			return tools.ErrorfResult("git pull failed: %s %v", strings.TrimSpace(stderr), err)
		}
		return tools.OKResult(map[string]any{"repo_path": repoDir, "output": out + stderr})

	case "git_push":
		remote := strings.TrimSpace(tools.ArgString(args, "remote", ""))
		branch := strings.TrimSpace(tools.ArgString(args, "branch", ""))
		if remote != "" && !isSafeGitRef(remote) {
			return tools.ErrorResult("invalid remote")
		}
		if branch != "" && !isSafeGitRef(branch) {
			return tools.ErrorResult("invalid branch")
		}
		if isNetworkRemote(ctx, repoDir, remote) {
			if ectx == nil || ectx.Approve == nil {
				return tools.ErrorResult("git_push to network remote denied: approval handler not configured")
			}
			ok, err := ectx.Approve(ctx, tools.ApprovalRequest{
				ToolName: "git_push",
				Kind:     "network",
				Summary:  fmt.Sprintf("Allow git push in %s", repoDir),
			})
			if err != nil || !ok {
				return tools.ErrorResult("git_push denied by user")
			}
		}
		gArgs := []string{"push"}
		if tools.ArgBool(args, "set_upstream", false) {
			gArgs = append(gArgs, "-u")
		}
		if tools.ArgBool(args, "force", false) {
			gArgs = append(gArgs, "--force-with-lease")
		}
		if remote != "" {
			gArgs = append(gArgs, remote)
		}
		if branch != "" {
			gArgs = append(gArgs, branch)
		}
		out, stderr, err := runGit(ctx, repoDir, gArgs...)
		if err != nil {
			return tools.ErrorfResult("git push failed: %s %v", strings.TrimSpace(stderr), err)
		}
		return tools.OKResult(map[string]any{"repo_path": repoDir, "output": out + stderr})

	default:
		return tools.ErrorfResult("unknown git tool: %s", name)
	}
}

func (g *GitServer) initRepo(ctx context.Context, ectx *tools.ExecContext, args map[string]any) tools.ToolResult {
	rawRepo := tools.ArgString(args, "repo_path", "")
	repoDir, err := authorizeGitPath(ectx, rawRepo)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		return tools.ErrorfResult("create directory %s: %v", repoDir, err)
	}
	gArgs := []string{"init"}
	if branch := strings.TrimSpace(tools.ArgString(args, "initial_branch", "")); branch != "" {
		if !isSafeGitRef(branch) {
			return tools.ErrorResult("invalid initial_branch")
		}
		gArgs = append(gArgs, "-b", branch)
	}
	out, stderr, err := runGit(ctx, repoDir, gArgs...)
	if err != nil {
		return tools.ErrorfResult("git init failed: %s %v", strings.TrimSpace(stderr), err)
	}
	return tools.OKResult(map[string]any{"repo_path": repoDir, "output": out})
}

func (g *GitServer) listRepos(ctx context.Context, ectx *tools.ExecContext, args map[string]any) tools.ToolResult {
	if ectx == nil || ectx.Folders == nil {
		return tools.ErrorResult("connected folder store is required")
	}
	var roots []string
	if customRoot := strings.TrimSpace(tools.ArgString(args, "root", "")); customRoot != "" {
		auth, err := authorizeGitPath(ectx, customRoot)
		if err != nil {
			return tools.ErrorResult(err.Error())
		}
		roots = []string{auth}
	} else {
		roots = ectx.Folders.AllowedRoots(ectx.ConversationID)
	}

	seen := map[string]struct{}{}
	repos := make([]map[string]any, 0)
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			if rel != "." && strings.Count(rel, string(filepath.Separator)) > 4 {
				return filepath.SkipDir
			}
			if d.Name() == ".git" {
				repoPath := filepath.Dir(path)
				if _, exists := seen[repoPath]; !exists {
					seen[repoPath] = struct{}{}
					branchOut, _, _ := runGit(ctx, repoPath, "rev-parse", "--abbrev-ref", "HEAD")
					repos = append(repos, map[string]any{
						"path":   repoPath,
						"name":   filepath.Base(repoPath),
						"branch": strings.TrimSpace(branchOut),
					})
				}
				return filepath.SkipDir
			}
			if d.Name() == "node_modules" || d.Name() == ".venv" {
				return filepath.SkipDir
			}
			return nil
		})
	}
	return tools.OKResult(map[string]any{"repos": repos, "count": len(repos)})
}
