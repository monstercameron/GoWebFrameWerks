package cdp

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// A helper or launcher inherits the browser switch, so they are checked first.
	if os.Getenv(fakeHelperEnv) != "" {
		fakeHelperMain()
	}
	if os.Getenv(fakeLauncherEnv) != "" {
		fakeLauncherMain()
	}
	if os.Getenv(fakeBrowserEnv) != "" {
		fakeBrowserMain()
	}
	os.Exit(m.Run())
}
