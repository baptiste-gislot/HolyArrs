package health

import (
	"os"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/parts"
)

func TestMain(m *testing.M) {
	// Test folders live in the test machine's temp dir, which inside a CI
	// container is never mapped; the unmapped check has its own tests.
	parts.Register()
	unmappedConfig = func(string) string { return "" }
	// The temp dir may be in memory, which the config folder check fails.
	configShare = func(string) (bool, string, error) { return false, "", nil }
	os.Exit(m.Run())
}
