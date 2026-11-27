package mcp

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"agy-gemini/internal/tools"
)

//go:embed janus_blender_bridge.py
var BlenderBridgeScript string

// BlenderInstance describes one running Blender bridge registered in blender_instances.json.
type BlenderInstance struct {
	PID       int    `json:"pid"`
	Port      int    `json:"port"`
	Token     string `json:"token"`
	Version   string `json:"version"`
	UpdatedAt int64  `json:"updated_at"`
}

type blenderRegistryFile struct {
	ProtocolVersion string            `json:"protocol_version"`
	Instances       []BlenderInstance `json:"instances"`
}

// DefaultBlenderDescriptorDir returns ~/.local/state/agy-gemini/blender (respecting XDG_STATE_HOME).
func DefaultBlenderDescriptorDir() string {
	if state := os.Getenv("XDG_STATE_HOME"); state != "" {
		return filepath.Join(state, "agy-gemini", "blender")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".", ".local", "state", "agy-gemini", "blender")
	}
	return filepath.Join(home, ".local", "state", "agy-gemini", "blender")
}

// DeployBlenderBridge writes janus_blender_bridge.py into ~/.config/blender/<version>/scripts/startup/.
func DeployBlenderBridge(blenderConfigRoot, version string) (string, error) {
	if version == "" {
		return "", errors.New("blender version is required")
	}
	if blenderConfigRoot == "" {
		if cfg := os.Getenv("XDG_CONFIG_HOME"); cfg != "" {
			blenderConfigRoot = filepath.Join(cfg, "blender")
		} else {
			home, _ := os.UserHomeDir()
			blenderConfigRoot = filepath.Join(home, ".config", "blender")
		}
	}
	startupDir := filepath.Join(blenderConfigRoot, version, "scripts", "startup")
	if err := os.MkdirAll(startupDir, 0o755); err != nil {
		return "", err
	}
	dst := filepath.Join(startupDir, "janus_blender_bridge.py")
	if err := os.WriteFile(dst, []byte(BlenderBridgeScript), 0o644); err != nil {
		return "", err
	}
	return dst, nil
}

// BlenderServer is the built-in Linux Blender MCP server (all 9 ops) speaking JSON-over-TCP
// to janus_blender_bridge.py instances listed in blender_instances.json.
type BlenderServer struct {
	DescriptorDir string
	Timeout       time.Duration
}

// NewBlenderServer creates a BlenderServer using descriptorDir (defaults to XDG state path).
func NewBlenderServer(descriptorDir string) *BlenderServer {
	if descriptorDir == "" {
		descriptorDir = DefaultBlenderDescriptorDir()
	}
	return &BlenderServer{
		DescriptorDir: descriptorDir,
		Timeout:       65 * time.Second,
	}
}

func (b *BlenderServer) Name() string { return "blender" }
func (b *BlenderServer) Close() error { return nil }

func (b *BlenderServer) ListTools(_ context.Context) ([]MCPToolSpec, error) {
	return []MCPToolSpec{
		{Name: "blender_get_scene_info", Description: "Return objects, cameras, render engine, and mode of the active Blender scene.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{}}},
		{Name: "blender_create_mesh", Description: "Create a primitive mesh, 3D text, or studio backdrop in Blender.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"type": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}, "location": map[string]any{"type": "array"}, "scale": map[string]any{"type": "array"}, "rotation": map[string]any{"type": "array"}, "text": map[string]any{"type": "string"}, "shade_smooth": map[string]any{"type": "boolean"}}}},
		{Name: "blender_modify_object", Description: "Modify location, rotation, scale, or visibility of a Blender object.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"object_name": map[string]any{"type": "string"}, "location": map[string]any{"type": "array"}, "rotation": map[string]any{"type": "array"}, "scale": map[string]any{"type": "array"}, "visible": map[string]any{"type": "boolean"}}}},
		{Name: "blender_apply_material", Description: "Apply or update a Principled BSDF material on an object.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"object_name": map[string]any{"type": "string"}, "material_name": map[string]any{"type": "string"}, "color_hex": map[string]any{"type": "string"}, "metallic": map[string]any{"type": "number"}, "roughness": map[string]any{"type": "number"}, "transmission": map[string]any{"type": "number"}, "emission_hex": map[string]any{"type": "string"}, "emission_strength": map[string]any{"type": "number"}, "ior": map[string]any{"type": "number"}}}},
		{Name: "blender_setup_lighting", Description: "Configure a studio lighting preset (three_point, studio, sun).", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"preset": map[string]any{"type": "string"}, "intensity": map[string]any{"type": "number"}, "world_strength": map[string]any{"type": "number"}}}},
		{Name: "blender_frame_camera", Description: "Create or position the scene camera to aim at a target object or origin.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"target": map[string]any{"type": "string"}, "location": map[string]any{"type": "array"}}}},
		{Name: "blender_viewport_snapshot", Description: "Capture an OpenGL viewport PNG snapshot.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"output_dir": map[string]any{"type": "string"}}}},
		{Name: "blender_delete_object", Description: "Delete one or more objects by name.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"object_names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}, "required": []any{"object_names"}}},
		{Name: "blender_execute_python", Description: "Execute Python code inside Blender's main thread.", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"code": map[string]any{"type": "string"}}, "required": []any{"code"}}},
	}, nil
}

var blenderToolActions = map[string]string{
	"blender_get_scene_info":    "get_scene_info",
	"blender_create_mesh":       "create_mesh",
	"blender_modify_object":     "modify_object",
	"blender_apply_material":    "apply_material",
	"blender_setup_lighting":    "setup_lighting",
	"blender_frame_camera":      "frame_camera",
	"blender_viewport_snapshot": "viewport_snapshot",
	"blender_delete_object":     "delete_object",
	"blender_execute_python":    "execute_python",
}

func (b *BlenderServer) findInstance(pidFilter int) (BlenderInstance, error) {
	descPath := filepath.Join(b.DescriptorDir, "blender_instances.json")
	data, err := os.ReadFile(descPath)
	if err != nil {
		return BlenderInstance{}, fmt.Errorf("no running Blender bridge found (%s): %w", descPath, err)
	}
	var reg blenderRegistryFile
	if err := json.Unmarshal(data, &reg); err != nil {
		return BlenderInstance{}, fmt.Errorf("invalid blender_instances.json: %w", err)
	}
	var alive []BlenderInstance
	for _, inst := range reg.Instances {
		if inst.Port <= 0 {
			continue
		}
		if inst.PID > 0 {
			if err := syscall.Kill(inst.PID, 0); err != nil {
				continue
			}
		}
		if pidFilter > 0 && inst.PID != pidFilter {
			continue
		}
		alive = append(alive, inst)
	}
	if len(alive) == 0 {
		return BlenderInstance{}, errors.New("no active Blender instances registered")
	}
	sort.Slice(alive, func(i, j int) bool {
		return alive[i].UpdatedAt > alive[j].UpdatedAt
	})
	return alive[0], nil
}

func (b *BlenderServer) CallTool(ctx context.Context, _ *tools.ExecContext, name string, args map[string]any) tools.ToolResult {
	action, ok := blenderToolActions[name]
	if !ok {
		return tools.ErrorfResult("unknown blender tool: %s", name)
	}
	pidFilter := tools.ArgInt(args, "pid", 0)
	inst, err := b.findInstance(pidFilter)
	if err != nil {
		return tools.ErrorResult(err.Error())
	}

	params := make(map[string]any, len(args))
	for k, v := range args {
		if k == "pid" {
			continue
		}
		params[k] = v
	}

	reqPayload, err := json.Marshal(map[string]any{
		"token":  inst.Token,
		"action": action,
		"params": params,
	})
	if err != nil {
		return tools.ErrorfResult("marshal blender request: %v", err)
	}
	reqPayload = append(reqPayload, '\n')

	timeout := b.Timeout
	if timeout <= 0 {
		timeout = 65 * time.Second
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", inst.Port))
	if err != nil {
		return tools.ErrorfResult("connect to Blender bridge 127.0.0.1:%d: %v", inst.Port, err)
	}
	defer conn.Close()

	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	if _, err := conn.Write(reqPayload); err != nil {
		return tools.ErrorfResult("send blender request: %v", err)
	}

	reader := bufio.NewReader(conn)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return tools.ErrorfResult("read blender response: %v", err)
	}

	var resp map[string]any
	if err := json.Unmarshal(line, &resp); err != nil {
		return tools.ErrorfResult("parse blender response: %v", err)
	}
	if status, _ := resp["status"].(string); !strings.EqualFold(status, "ok") {
		msg := tools.ArgString(resp, "message", "")
		if msg == "" {
			msg = tools.ArgString(resp, "traceback", string(line))
		}
		return tools.ErrorfResult("blender error (%s): %s", tools.ArgString(resp, "code", "ERROR"), msg)
	}

	if data, ok := resp["data"].(map[string]any); ok {
		return tools.OKResult(data)
	}
	return tools.OKResult(map[string]any{"data": resp["data"]})
}
