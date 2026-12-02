package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunPythonExecutionAndIsolation(t *testing.T) {
	if !PythonAvailable() {
		t.Skip("python3 not installed")
	}

	stateDir := t.TempDir()
	workDir := t.TempDir()
	sb := NewSandbox()
	cm := NewCommandManager(sb)
	folders, err := NewFolderStore(stateDir, []string{workDir}, nil, sb.EffectiveAvailable)
	if err != nil {
		t.Fatal(err)
	}
	folders.SetActiveAccount("acct-py", "PyUser")
	if _, _, err := folders.AttachFolder("chat-py", workDir); err != nil {
		t.Fatal(err)
	}

	disp := NewDispatcher(Config{
		Folders:             folders,
		Commands:            cm,
		EnableRemoteCommand: true,
		EnablePythonTool:    true,
		RunPythonTimeout:    5 * time.Second,
	})
	ctx := context.Background()
	ec := ExecContext{ChatID: "chat-py", AccountKey: "acct-py"}

	// 1. Validation & disabled checks.
	if r := disp.Dispatch(ctx, ec, "run_python", nil); r.Data["error"] == nil {
		t.Fatalf("expected error for missing Code, got %#v", r.Data)
	}
	dispDisabled := NewDispatcher(Config{
		Folders:             folders,
		Commands:            cm,
		EnableRemoteCommand: true,
		EnablePythonTool:    false,
	})
	if r := dispDisabled.Dispatch(ctx, ec, "run_python", map[string]any{"Code": "print(1)"}); r.Data["error"] == nil {
		t.Fatalf("expected error when EnablePythonTool=false, got %#v", r.Data)
	}

	// 2. Normal execution: GEMINI_WORKSPACE_DIR & connected folder access.
	targetOut := filepath.Join(workDir, "py_out.txt")
	code := fmt.Sprintf(`
import os, sys
ws = os.environ.get("GEMINI_WORKSPACE_DIR", "")
assert ws and os.path.isdir(ws), f"bad ws={ws}"
with open(%q, "w") as f:
    f.write("from-python")
print("sum=", 21 + 21)
print("err-line", file=sys.stderr)
`, targetOut)
	res := disp.Dispatch(ctx, ec, "run_python", map[string]any{"Code": code})
	if res.Data["error"] != nil {
		t.Fatalf("unexpected run_python error: %#v", res.Data)
	}
	if res.Data["exit_code"] != 0 {
		t.Fatalf("expected exit_code 0, got %#v", res.Data)
	}
	if stdout, _ := res.Data["stdout"].(string); !strings.Contains(stdout, "sum= 42") {
		t.Fatalf("unexpected stdout: %q", stdout)
	}
	if stderr, _ := res.Data["stderr"].(string); !strings.Contains(stderr, "err-line") {
		t.Fatalf("unexpected stderr: %q", stderr)
	}
	written, err := os.ReadFile(targetOut)
	if err != nil || string(written) != "from-python" {
		t.Fatalf("expected connected folder file written, err=%v content=%q", err, string(written))
	}

	// 3. Non-zero exit code & input() EOF failure must return valid {stdout, stderr, exit_code}, not SoftError.
	resErr := disp.Dispatch(ctx, ec, "RunPython", map[string]any{
		"code": "import sys\ntry:\n    input()\nexcept EOFError as e:\n    print('eof-ok')\nsys.exit(3)\n",
	})
	if resErr.Data["error"] != nil {
		t.Fatalf("non-zero python exit should not be SoftError, got %#v", resErr.Data)
	}
	if resErr.Data["exit_code"] != 3 {
		t.Fatalf("expected exit_code=3, got %#v", resErr.Data)
	}
	if stdout, _ := resErr.Data["stdout"].(string); !strings.Contains(stdout, "eof-ok") {
		t.Fatalf("expected input() to hit EOF immediately, got %#v", resErr.Data)
	}

	// 4. Network isolation inside bwrap (when available).
	if sb.Available() {
		netRes := disp.Dispatch(ctx, ec, "run_python", map[string]any{
			"Code": `
import socket
s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
s.settimeout(1.0)
try:
    s.connect(("1.1.1.1", 443))
    print("UNEXPECTED_CONNECT")
except OSError as e:
    print("NET_BLOCKED", type(e).__name__, e.errno)
`,
		})
		if netRes.Data["error"] != nil || netRes.Data["exit_code"] != 0 {
			t.Fatalf("unexpected net check failure: %#v", netRes.Data)
		}
		if out, _ := netRes.Data["stdout"].(string); !strings.Contains(out, "NET_BLOCKED") {
			t.Fatalf("expected network blocked under bwrap, got %#v", netRes.Data)
		}
	}

	// 5. Timeout kills runaway python process cleanly.
	dispTimeout := NewDispatcher(Config{
		Folders:             folders,
		Commands:            cm,
		EnableRemoteCommand: true,
		EnablePythonTool:    true,
		RunPythonTimeout:    400 * time.Millisecond,
	})
	toRes := dispTimeout.Dispatch(ctx, ec, "run_python", map[string]any{
		"Code": "import time\ntime.sleep(10)\n",
	})
	errMsg, _ := toRes.Data["error"].(string)
	if !strings.Contains(errMsg, "timed out") {
		t.Fatalf("expected timeout SoftError, got %#v", toRes.Data)
	}
}
