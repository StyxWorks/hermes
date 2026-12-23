// Package testguard stops a test binary whose memory use runs away.
package testguard

import (
	"fmt"
	"os"
	"runtime/metrics"
	"testing"
	"time"
)

const limit = 1 << 30 // 1 GiB per test binary

// Run runs the package's tests under the memory limit. Call it from TestMain.
func Run(m *testing.M) {
	go watch(limit, os.Exit)
	os.Exit(m.Run())
}

// watch blocks until the Go memory in use exceeds maxBytes, then reports it and
// calls exit with code 2.
func watch(maxBytes uint64, exit func(code int)) {
	s := []metrics.Sample{
		{Name: "/memory/classes/total:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
	}
	for range time.Tick(50 * time.Millisecond) {
		metrics.Read(s)
		if used := s[0].Value.Uint64() - s[1].Value.Uint64(); used > maxBytes {
			fmt.Fprintf(os.Stderr, "testguard: test binary used %d MiB, limit is %d MiB; aborting\n", used>>20, maxBytes>>20)
			exit(2)
			return
		}
	}
}
