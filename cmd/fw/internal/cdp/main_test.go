package cdp

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if os.Getenv(fakeBrowserEnv) != "" {
		fakeBrowserMain()
	}
	os.Exit(m.Run())
}
