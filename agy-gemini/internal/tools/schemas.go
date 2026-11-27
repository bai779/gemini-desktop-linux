package tools

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"agy-gemini/assets/schemas"
)

const maxToolNameLen = 128

var schemaFiles = []string{
	"device_tools_agent.json",
	"desktop_browser_tools_agent.json",
	"desktop_computer_use_agent.json",
	"client_workspace_agent.json",
}

type schemaGroupFile struct {
	GroupName  string     `json:"groupName"`
	Operations []ToolSpec `json:"operations"`
}

var (
	firstPartyOnce  sync.Once
	firstPartySpecs []ToolSpec
	firstPartyErr   error
)

func loadFirstPartySchemas() ([]ToolSpec, error) {
	firstPartyOnce.Do(func() {
		var all []ToolSpec
		for _, fname := range schemaFiles {
			data, err := schemas.FS.ReadFile(fname)
			if err != nil {
				firstPartyErr = fmt.Errorf("read embedded schema %s: %w", fname, err)
				return
			}
			var grp schemaGroupFile
			if err := json.Unmarshal(data, &grp); err != nil {
				firstPartyErr = fmt.Errorf("parse embedded schema %s: %w", fname, err)
				return
			}
			for _, op := range grp.Operations {
				if op.Gate == "disabled" {
					continue
				}
				if op.Name == "run_applescript" || op.Gate == "cua_applescript" {
					continue
				}
				if len(op.Name) > maxToolNameLen {
					op.Name = op.Name[:maxToolNameLen]
				}
				op.Group = grp.GroupName
				op = adaptSpecForLinux(op)
				all = append(all, op)
			}
		}
		firstPartySpecs = all
	})
	return firstPartySpecs, firstPartyErr
}

func adaptSpecForLinux(op ToolSpec) ToolSpec {
	op.Description = strings.ReplaceAll(op.Description, "The operating system is macOS.", "The operating system is Linux.")
	op.Description = strings.ReplaceAll(op.Description, "native macOS apps", "native Linux desktop apps")
	op.Description = strings.ReplaceAll(op.Description, "local Mac filesystem", "local Linux filesystem")

	if op.Name == "run_command" || op.Gate == "dynamic_run_command" {
		op.InputSchema = map[string]any{
			"type": "object",
			"properties": map[string]any{
				"CommandLine": map[string]any{
					"type":        "string",
					"description": "The exact bash command line to execute on Linux.",
				},
				"WaitMsBeforeAsync": map[string]any{
					"type":        "integer",
					"description": "Milliseconds to wait for completion before returning background status (maximum 10000).",
				},
				"Cwd": map[string]any{
					"type":        "string",
					"description": "Optional absolute working directory for the command. Defaults to $HOME (agent home).",
				},
				"RequiresNetworkAccess": map[string]any{
					"type":        "boolean",
					"description": "Whether this command requires outbound network access. Defaults to false; setting true prompts for user approval.",
				},
				"intent": map[string]any{
					"type":        "string",
					"description": "User-language explanation of why this command is being run, displayed in approval prompts.",
				},
			},
			"required": []any{"CommandLine", "WaitMsBeforeAsync"},
		}
	}
	return op
}

func cloneToolSpec(s ToolSpec) ToolSpec {
	out := s
	if s.InputSchema != nil {
		if b, err := json.Marshal(s.InputSchema); err == nil {
			var m map[string]any
			if err := json.Unmarshal(b, &m); err == nil {
				out.InputSchema = m
			}
		}
	}
	return out
}

// FirstPartyToolDeclarations returns all enabled Linux first-party tool specs loaded from
// assets/schemas/*.json, with gate:disabled and macOS-only run_applescript stripped and
// Linux/bash run_command schema dynamically injected.
func FirstPartyToolDeclarations() []ToolSpec {
	specs, err := loadFirstPartySchemas()
	if err != nil {
		return nil
	}
	out := make([]ToolSpec, len(specs))
	for i, s := range specs {
		out[i] = cloneToolSpec(s)
	}
	return out
}

// FirstPartyToolDeclarationsByGroup returns enabled first-party specs belonging to groupName.
func FirstPartyToolDeclarationsByGroup(groupName string) []ToolSpec {
	specs, err := loadFirstPartySchemas()
	if err != nil {
		return nil
	}
	var out []ToolSpec
	for _, s := range specs {
		if s.Group == groupName {
			out = append(out, cloneToolSpec(s))
		}
	}
	return out
}

// FirstPartyToolSpec looks up a single enabled first-party tool spec by name.
func FirstPartyToolSpec(name string) (ToolSpec, bool) {
	specs, err := loadFirstPartySchemas()
	if err != nil {
		return ToolSpec{}, false
	}
	for _, s := range specs {
		if s.Name == name {
			return cloneToolSpec(s), true
		}
	}
	return ToolSpec{}, false
}

// ExtraClientToolDeclarations returns declarations for built-in auxiliary client tools
// (manage_task, schedule, read_file, list_skills, lookup_skill, lookup_skills).
func ExtraClientToolDeclarations() []ToolSpec {
	return []ToolSpec{
		{
			Group:       "device_tools_agent",
			Name:        "manage_task",
			Description: "Manage background command tasks: list active tasks, check status, send stdin input, or kill a running task.",
			ReadOnly:    false,
			Destructive: false,
			Gate:        "always",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"Action": map[string]any{
						"type":        "string",
						"enum":        []any{"list", "status", "send_input", "kill"},
						"description": "Action to perform on background tasks.",
					},
					"TaskId": map[string]any{
						"type":        "string",
						"description": "Task/Command ID for status, send_input, or kill.",
					},
					"Input": map[string]any{
						"type":        "string",
						"description": "Standard input string to write when Action is send_input.",
					},
				},
				"required": []any{"Action"},
			},
		},
		{
			Group:       "device_tools_agent",
			Name:        "schedule",
			Description: "Schedule a one-shot timer (DurationSeconds) or recurring 5-field cron job (CronExpression) that delivers Prompt when triggered.",
			ReadOnly:    false,
			Destructive: false,
			Gate:        "always",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"Prompt": map[string]any{
						"type":        "string",
						"description": "Message delivered when the timer or cron fires.",
					},
					"DurationSeconds": map[string]any{
						"type":        "integer",
						"description": "Seconds to wait for a one-shot timer. Mutually exclusive with CronExpression.",
					},
					"CronExpression": map[string]any{
						"type":        "string",
						"description": "Standard 5-field cron expression (min hour dom mon dow). Mutually exclusive with DurationSeconds.",
					},
					"MaxIterations": map[string]any{
						"type":        "integer",
						"description": "Optional maximum number of triggers for recurring cron jobs.",
					},
				},
				"required": []any{"Prompt"},
			},
		},
		{
			Group:       "device_tools_agent",
			Name:        "read_file",
			Description: "Read the contents of a file (alias for view_file). Supports Path or AbsolutePath with optional 1-indexed StartLine and EndLine.",
			ReadOnly:    true,
			Destructive: false,
			Gate:        "always",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"Path": map[string]any{
						"type":        "string",
						"description": "Absolute path to the file to read.",
					},
					"AbsolutePath": map[string]any{
						"type":        "string",
						"description": "Alias for Path.",
					},
					"StartLine": map[string]any{
						"type":        "integer",
						"description": "Optional 1-indexed inclusive start line.",
					},
					"EndLine": map[string]any{
						"type":        "integer",
						"description": "Optional 1-indexed inclusive end line.",
					},
				},
			},
		},
		{
			Group:       "device_tools_agent",
			Name:        "list_skills",
			Description: "List locally installed skills and their descriptions from ~/.gemini/skills.",
			ReadOnly:    true,
			Destructive: false,
			Gate:        "always",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Group:       "device_tools_agent",
			Name:        "lookup_skill",
			Description: "Read the SKILL.md instructions for a single installed skill by name.",
			ReadOnly:    true,
			Destructive: false,
			Gate:        "always",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"Name": map[string]any{
						"type":        "string",
						"description": "Skill name to look up.",
					},
				},
				"required": []any{"Name"},
			},
		},
		{
			Group:       "device_tools_agent",
			Name:        "lookup_skills",
			Description: "Read SKILL.md instructions for multiple installed skills by name.",
			ReadOnly:    true,
			Destructive: false,
			Gate:        "always",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"Names": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "List of skill names to look up.",
					},
				},
				"required": []any{"Names"},
			},
		},
	}
}
