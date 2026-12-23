//go:build integration

package integration

import (
	"testing"

	"github.com/styxworks/hermes/internal/testguard"
)

func TestMain(m *testing.M) {
	testguard.Run(m)
}
