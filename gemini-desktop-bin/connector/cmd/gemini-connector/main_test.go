package main

import (
	"testing"

	"gemini-connector/internal/proto"
)

func TestParseFlagsAndDefaults(t *testing.T) {
	opts, logFile, err := parseFlags([]string{
		"--session_pipe=/run/user/1000/custom.sock",
		"--parent_pid=1234",
		"--env=staging",
		"--state_dir=" + t.TempDir(),
		"--network_access=never",
		"--enable_network_access_allow_for_chat=true",
		"--enable_vm_coexistence=true",
		"--dev_sign_in=loopback",
		"--no_pause",
		"--session_routing_key=k1, k2",
		"--working_dir=/tmp/a,/tmp/b",
	}, nil)
	if logFile != nil {
		defer logFile.Close()
	}
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if opts.SessionPipe != "/run/user/1000/custom.sock" || opts.ParentPID != 1234 || opts.Env != "staging" {
		t.Fatalf("unexpected basic opts: %#v", opts)
	}
	if opts.NetworkPolicy != proto.NetworkAccessNever || !opts.EnableNetworkAccessAllowChat || !opts.EnableVMCoexistence {
		t.Fatalf("unexpected policy/capability opts: %#v", opts)
	}
	if len(opts.SessionRoutingKeys) != 2 || len(opts.WorkingDirs) != 2 {
		t.Fatalf("unexpected CSV parsing: keys=%v dirs=%v", opts.SessionRoutingKeys, opts.WorkingDirs)
	}
	if _, lf, err := parseFlags([]string{"--network_access=bogus", "--state_dir=" + t.TempDir()}, nil); err == nil {
		if lf != nil {
			lf.Close()
		}
		t.Fatal("expected invalid --network_access error")
	}
	if _, lf, err := parseFlags([]string{"--dev_sign_in=device", "--state_dir=" + t.TempDir()}, nil); err == nil {
		if lf != nil {
			lf.Close()
		}
		t.Fatal("expected invalid --dev_sign_in error")
	}
}
