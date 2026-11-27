package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	defaultRingBufferBytes = 512 * 1024 // 512 KiB per stream
	maxWaitMsBeforeAsync   = 10000
	maxStatusWaitSeconds   = 45
	minSendInputWaitMs     = 500
	maxSendInputWaitMs     = 10000
)

// ringBuffer keeps the most recent maxBytes written to it.
type ringBuffer struct {
	mu        sync.Mutex
	buf       []byte
	maxBytes  int
	truncated bool
}

func newRingBuffer(maxBytes int) *ringBuffer {
	if maxBytes <= 0 {
		maxBytes = defaultRingBufferBytes
	}
	return &ringBuffer{maxBytes: maxBytes}
}

func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := len(p)
	if n >= r.maxBytes {
		r.buf = append(r.buf[:0], p[n-r.maxBytes:]...)
		r.truncated = true
		return n, nil
	}
	if len(r.buf)+n > r.maxBytes {
		drop := len(r.buf) + n - r.maxBytes
		r.buf = append(r.buf[drop:], p...)
		r.truncated = true
		return n, nil
	}
	r.buf = append(r.buf, p...)
	return n, nil
}

func (r *ringBuffer) StringTail(maxChars int) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := string(r.buf)
	trunc := r.truncated
	if maxChars > 0 && len(s) > maxChars {
		s = s[len(s)-maxChars:]
		trunc = true
	}
	return s, trunc
}

// RunningCommand tracks a command started via run_command.
type RunningCommand struct {
	ID          string
	CommandLine string
	Cwd         string
	Sandboxed   bool
	StartedAt   time.Time

	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *ringBuffer
	stderr *ringBuffer
	done   chan struct{}

	mu       sync.Mutex
	finished bool
	exitCode int
	errMsg   string
}

func (rc *RunningCommand) isDone() bool {
	select {
	case <-rc.done:
		return true
	default:
		return false
	}
}

func (rc *RunningCommand) snapshot(maxChars int) map[string]any {
	rc.mu.Lock()
	finished := rc.finished
	exitCode := rc.exitCode
	errMsg := rc.errMsg
	rc.mu.Unlock()

	stdoutStr, stdoutTrunc := rc.stdout.StringTail(maxChars)
	stderrStr, stderrTrunc := rc.stderr.StringTail(maxChars)

	status := "running"
	if finished {
		status = "done"
	}
	out := map[string]any{
		"command_id": rc.ID,
		"status":     status,
		"stdout":     stdoutStr,
		"stderr":     stderrStr,
		"sandboxed":  rc.Sandboxed,
	}
	if stdoutTrunc || stderrTrunc {
		out["truncated"] = true
	}
	if finished {
		out["exit_code"] = exitCode
		if errMsg != "" {
			out["error"] = errMsg
		}
	}
	return out
}

func (rc *RunningCommand) terminate() error {
	rc.mu.Lock()
	if rc.finished {
		rc.mu.Unlock()
		return nil
	}
	cmd := rc.cmd
	stdin := rc.stdin
	rc.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		pid := cmd.Process.Pid
		// Kill entire process group first.
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		select {
		case <-rc.done:
			return nil
		case <-time.After(300 * time.Millisecond):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = cmd.Process.Kill()
		}
	}
	return nil
}

// CommandRegistry manages running and completed shell commands.
type CommandRegistry struct {
	Sandbox *SandboxRunner

	seq  atomic.Uint64
	mu   sync.RWMutex
	cmds map[string]*RunningCommand
}

// NewCommandRegistry creates a CommandRegistry backed by sandbox (or a default SandboxRunner).
func NewCommandRegistry(sandbox *SandboxRunner) *CommandRegistry {
	if sandbox == nil {
		sandbox = NewSandboxRunner()
	}
	return &CommandRegistry{
		Sandbox: sandbox,
		cmds:    make(map[string]*RunningCommand),
	}
}

// Close terminates all still-running commands managed by this registry.
func (cr *CommandRegistry) Close() {
	cr.mu.RLock()
	list := make([]*RunningCommand, 0, len(cr.cmds))
	for _, c := range cr.cmds {
		list = append(list, c)
	}
	cr.mu.RUnlock()

	for _, c := range list {
		if !c.isDone() {
			_ = c.terminate()
		}
	}
}

func (cr *CommandRegistry) nextID() string {
	n := cr.seq.Add(1)
	return fmt.Sprintf("cmd-%d", n)
}

func (cr *CommandRegistry) get(id string) (*RunningCommand, bool) {
	cr.mu.RLock()
	defer cr.mu.RUnlock()
	rc, ok := cr.cmds[id]
	return rc, ok
}

// RunCommand executes a bash command in the sandbox and waits up to waitMs before backgrounding.
func (cr *CommandRegistry) RunCommand(ctx context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	cmdLine := strings.TrimSpace(ArgString(args, "CommandLine", ""))
	if cmdLine == "" {
		return ErrorResult("CommandLine is required")
	}
	waitMs := ArgInt(args, "WaitMsBeforeAsync", 5000)
	if waitMs < 0 {
		waitMs = 0
	}
	if waitMs > maxWaitMsBeforeAsync {
		waitMs = maxWaitMsBeforeAsync
	}

	reqNet := ArgBool(args, "RequiresNetworkAccess", false)
	intent := ArgString(args, "intent", "")

	if reqNet {
		if ectx == nil || ectx.Approve == nil {
			return ErrorResult("network access denied: approval handler not configured")
		}
		approved, err := ectx.Approve(ctx, ApprovalRequest{
			ToolName: "run_command",
			Kind:     "network",
			Intent:   intent,
			Summary:  fmt.Sprintf("Allow command with network access: %s", cmdLine),
			Details: map[string]any{
				"command_line": cmdLine,
				"intent":       intent,
			},
		})
		if err != nil {
			return ErrorfResult("network approval error: %v", err)
		}
		if !approved {
			return ErrorResult("network access denied by user")
		}
	}

	agentHome := ""
	wsDir := ""
	var connected []string
	if ectx != nil {
		agentHome = ectx.AgentHome
		wsDir = ectx.WorkspaceDir
		if ectx.Folders != nil {
			connected = ectx.Folders.AllowedRoots(ectx.ConversationID)
		}
	}
	if agentHome == "" {
		agentHome = DefaultAgentHome()
	}
	if wsDir == "" {
		wsDir = DefaultWorkspaceDir()
	}

	cwd := strings.TrimSpace(ArgString(args, "Cwd", ""))
	if cwd != "" {
		if ectx != nil && ectx.Folders != nil {
			authCwd, err := ectx.Folders.AuthorizePath(ectx.ConversationID, cwd, agentHome, wsDir)
			if err != nil {
				return ErrorResult(err.Error())
			}
			cwd = authCwd
		} else {
			expanded := ExpandPath(cwd, agentHome, wsDir)
			resolved, err := ResolveCanonical(expanded)
			if err != nil {
				return ErrorResult(err.Error())
			}
			cwd = resolved
		}
	} else {
		cwd = agentHome
	}

	// Detached context so background commands survive the tool call's ctx return.
	cmd, sandboxed, err := cr.Sandbox.PrepareCommand(context.Background(), SandboxConfig{
		AgentHome:        agentHome,
		WorkspaceDir:     wsDir,
		ConnectedFolders: connected,
		Cwd:              cwd,
		AllowNetwork:     reqNet,
	}, []string{"/bin/bash", "-c", cmdLine})
	if err != nil {
		return ErrorfResult("failed to prepare sandboxed command: %v", err)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return ErrorfResult("failed to create stdin pipe: %v", err)
	}
	stdoutBuf := newRingBuffer(defaultRingBufferBytes)
	stderrBuf := newRingBuffer(defaultRingBufferBytes)
	cmd.Stdout = stdoutBuf
	cmd.Stderr = stderrBuf

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return ErrorfResult("failed to start command: %v", err)
	}

	rc := &RunningCommand{
		ID:          cr.nextID(),
		CommandLine: cmdLine,
		Cwd:         cwd,
		Sandboxed:   sandboxed,
		StartedAt:   time.Now(),
		cmd:         cmd,
		stdin:       stdin,
		stdout:      stdoutBuf,
		stderr:      stderrBuf,
		done:        make(chan struct{}),
	}

	cr.mu.Lock()
	cr.cmds[rc.ID] = rc
	cr.mu.Unlock()

	go func() {
		waitErr := cmd.Wait()
		code := 0
		errMsg := ""
		if waitErr != nil {
			var exitErr *exec.ExitError
			if errors.As(waitErr, &exitErr) {
				code = exitErr.ExitCode()
			} else {
				code = -1
				errMsg = waitErr.Error()
			}
		}
		rc.mu.Lock()
		rc.finished = true
		rc.exitCode = code
		rc.errMsg = errMsg
		rc.mu.Unlock()
		_ = stdin.Close()
		close(rc.done)
	}()

	if waitMs > 0 {
		timer := time.NewTimer(time.Duration(waitMs) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-rc.done:
		case <-timer.C:
		case <-ctx.Done():
		}
	}

	snap := rc.snapshot(0)
	if !rc.isDone() {
		snap["status"] = "background"
	}
	return OKResult(snap)
}

// CommandStatus returns the current status and buffered output of a background command.
func (cr *CommandRegistry) CommandStatus(ctx context.Context, _ *ExecContext, args map[string]any) ToolResult {
	id := strings.TrimSpace(ArgString(args, "CommandId", ""))
	if id == "" {
		return ErrorResult("CommandId is required")
	}
	rc, ok := cr.get(id)
	if !ok {
		return ErrorfResult("unknown command_id: %s", id)
	}

	waitSec := ArgInt(args, "WaitDurationSeconds", 0)
	if waitSec < 0 {
		waitSec = 0
	}
	if waitSec > maxStatusWaitSeconds {
		waitSec = maxStatusWaitSeconds
	}
	maxChars := ArgInt(args, "OutputCharacterCount", 0)

	if waitSec > 0 && !rc.isDone() {
		timer := time.NewTimer(time.Duration(waitSec) * time.Second)
		defer timer.Stop()
		select {
		case <-rc.done:
		case <-timer.C:
		case <-ctx.Done():
		}
	}

	return OKResult(rc.snapshot(maxChars))
}

// SendCommandInput writes stdin to a running command or terminates it.
func (cr *CommandRegistry) SendCommandInput(ctx context.Context, _ *ExecContext, args map[string]any) ToolResult {
	id := strings.TrimSpace(ArgString(args, "CommandId", ""))
	if id == "" {
		return ErrorResult("CommandId is required")
	}
	rc, ok := cr.get(id)
	if !ok {
		return ErrorfResult("unknown command_id: %s", id)
	}

	_, hasInputKey := args["Input"]
	inputVal := ArgString(args, "Input", "")
	hasInput := hasInputKey && inputVal != ""
	terminate := ArgBool(args, "Terminate", false)

	if hasInput == terminate {
		return ErrorResult("exactly one of Input or Terminate must be specified")
	}

	waitMs := ArgInt(args, "WaitMs", minSendInputWaitMs)
	if waitMs < minSendInputWaitMs || waitMs > maxSendInputWaitMs {
		return ErrorfResult("WaitMs must be between %d and %d", minSendInputWaitMs, maxSendInputWaitMs)
	}

	if terminate {
		if err := rc.terminate(); err != nil {
			return ErrorfResult("failed to terminate command %s: %v", id, err)
		}
	} else {
		if rc.isDone() {
			return ErrorfResult("command %s has already finished", id)
		}
		if _, err := io.WriteString(rc.stdin, inputVal); err != nil {
			return ErrorfResult("failed to write stdin to command %s: %v", id, err)
		}
	}

	timer := time.NewTimer(time.Duration(waitMs) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-rc.done:
	case <-timer.C:
	case <-ctx.Done():
	}

	return OKResult(rc.snapshot(0))
}

// ManageTask handles the manage_task tool (list | status | send_input | kill).
func (cr *CommandRegistry) ManageTask(ctx context.Context, ectx *ExecContext, args map[string]any) ToolResult {
	action := strings.ToLower(strings.TrimSpace(ArgString(args, "Action", "")))
	switch action {
	case "list":
		cr.mu.RLock()
		tasks := make([]map[string]any, 0, len(cr.cmds))
		for _, rc := range cr.cmds {
			status := "running"
			if rc.isDone() {
				status = "done"
			}
			tasks = append(tasks, map[string]any{
				"task_id":      rc.ID,
				"command_line": rc.CommandLine,
				"status":       status,
				"started_at":   rc.StartedAt.Unix(),
			})
		}
		cr.mu.RUnlock()
		return OKResult(map[string]any{"tasks": tasks})

	case "status":
		id := strings.TrimSpace(ArgString(args, "TaskId", ""))
		if id == "" {
			return ErrorResult("TaskId is required for status")
		}
		return cr.CommandStatus(ctx, ectx, map[string]any{
			"CommandId":           id,
			"WaitDurationSeconds": 0,
		})

	case "send_input":
		id := strings.TrimSpace(ArgString(args, "TaskId", ""))
		input := ArgString(args, "Input", "")
		if id == "" || input == "" {
			return ErrorResult("TaskId and Input are required for send_input")
		}
		return cr.SendCommandInput(ctx, ectx, map[string]any{
			"CommandId": id,
			"Input":     input,
			"WaitMs":    minSendInputWaitMs,
		})

	case "kill":
		id := strings.TrimSpace(ArgString(args, "TaskId", ""))
		if id == "" {
			return ErrorResult("TaskId is required for kill")
		}
		return cr.SendCommandInput(ctx, ectx, map[string]any{
			"CommandId": id,
			"Terminate": true,
			"WaitMs":    minSendInputWaitMs,
		})

	default:
		return ErrorfResult("unsupported manage_task Action %q; expected list, status, send_input, or kill", action)
	}
}
