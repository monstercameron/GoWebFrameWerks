package delvetest

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// BuildFakeDlv compiles the fakedlv command into t.TempDir and returns its
// path, for tests that run it as FW_DLV or ManagerOptions.Dlv. It must run from
// a package inside the cmd/fw module.
func BuildFakeDlv(t testing.TB) string {
	t.Helper()
	name := "dlv"
	if runtime.GOOS == "windows" {
		name = "dlv.exe"
	}
	out := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("go", "build", "-o", out, "github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve/delvetest/fakedlv")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fakedlv: %v\n%s", err, b)
	}
	return out
}

// Env returns the environment that makes the fakedlv binary simulate script and
// record its command line in argsFile (which may be empty).
func Env(t testing.TB, script Script, argsFile string) []string {
	t.Helper()
	b, err := json.Marshal(script)
	if err != nil {
		t.Fatalf("marshal script: %v", err)
	}
	env := []string{"FW_FAKE_DLV_SCRIPT=" + string(b)}
	if argsFile != "" {
		env = append(env, "FW_FAKE_DLV_ARGS="+argsFile)
	}
	return env
}

// ReadArgs returns the command line fakedlv recorded in argsFile.
func ReadArgs(t testing.TB, argsFile string) []string {
	t.Helper()
	b, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read fakedlv args: %v", err)
	}
	var args []string
	if err := json.Unmarshal(b, &args); err != nil {
		t.Fatalf("decode fakedlv args: %v", err)
	}
	return args
}
