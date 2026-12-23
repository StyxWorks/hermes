package testguard

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

const childEnv = "TESTGUARD_TEST_CHILD"

// The real abort ends the process, so it is observed from a child process.
func TestWatchAbortsProcessOverLimit(t *testing.T) {
	if os.Getenv(childEnv) == "1" {
		allocatePastLimit()
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWatchAbortsProcessOverLimit$", "-test.timeout=20s")
	cmd.Env = append(os.Environ(), childEnv+"=1")

	out, err := cmd.CombinedOutput()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Fatalf("child error = %v, want exit code 2; output:\n%s", err, out)
	}
	if !strings.Contains(string(out), "testguard: test binary used ") {
		t.Errorf("child output lacks the testguard message:\n%s", out)
	}
}

// allocatePastLimit goes over a 64 MiB limit. It stops at 256 MiB and returns
// after a short wait, so the child ends on its own if the watcher is broken.
func allocatePastLimit() {
	go watch(64<<20, os.Exit)
	var held [][]byte
	for range 256 {
		b := make([]byte, 1<<20)
		for i := 0; i < len(b); i += 4096 {
			b[i] = 1
		}
		held = append(held, b)
	}
	time.Sleep(2 * time.Second)
	runtime.KeepAlive(held)
}

// Covers the abort branch in this process, where coverage is recorded.
func TestWatchRequestsExitCode2(t *testing.T) {
	code := 0
	t.Log("the testguard line that follows is expected")

	watch(1, func(c int) { code = c })

	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
}
