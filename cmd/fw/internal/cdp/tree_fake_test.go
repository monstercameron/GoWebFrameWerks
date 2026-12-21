package cdp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// The fake browser can start a chain of helper processes, as a real browser
// starts renderers and crash handlers. Each helper inherits stderr, holds a
// file open inside the profile and records its PID.
const (
	fakeHelpersEnv  = "FW_CDP_FAKE_HELPERS" // directory the helpers record PIDs in
	fakeHelperEnv   = "FW_CDP_FAKE_HELPER"  // set in a helper: its depth
	fakeProfileEnv  = "FW_CDP_FAKE_PROFILE"
	fakeLauncherEnv = "FW_CDP_FAKE_LAUNCHER" // profile root of a launcher process

	fakeHelperDepth = 2
	// fakeHelperLife ends a helper that a failed test left running.
	fakeHelperLife = 2 * time.Minute
)

// startFakeHelper starts a helper and returns once it and its own helpers are
// ready.
func startFakeHelper(profile string, depth int) error {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), fakeHelperEnv+"="+strconv.Itoa(depth), fakeProfileEnv+"="+profile)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if strings.TrimSpace(line) != "ready" {
		return errors.Join(errors.New("helper did not get ready"), err)
	}
	return nil
}

// fakeHelperMain runs one helper. It never returns.
func fakeHelperMain() {
	fail := func(err error) {
		fmt.Fprintln(os.Stderr, "fake helper:", err)
		os.Exit(2)
	}
	depth, err := strconv.Atoi(os.Getenv(fakeHelperEnv))
	if err != nil {
		fail(err)
	}
	profile, pid := os.Getenv(fakeProfileEnv), strconv.Itoa(os.Getpid())
	held, err := os.Create(filepath.Join(profile, "held-"+pid))
	if err != nil {
		fail(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv(fakeHelpersEnv), pid), nil, 0o600); err != nil {
		fail(err)
	}
	if depth > 1 {
		if err := startFakeHelper(profile, depth-1); err != nil {
			fail(err)
		}
	}
	fmt.Println("ready")
	<-time.After(fakeHelperLife)
	runtime.KeepAlive(held)
	os.Exit(0)
}

// fakeLauncherMain stands for a dev server: it launches a fake browser and then
// waits to be killed. It never returns.
func fakeLauncherMain() {
	root := os.Getenv(fakeLauncherEnv)
	_ = os.Unsetenv(fakeLauncherEnv)
	_ = os.Setenv(fakeBrowserEnv, "1")
	b, err := Launch(context.Background(), LaunchOptions{Executable: os.Args[0], ProfileRoot: root, Mode: ModePort})
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake launcher:", err)
		os.Exit(2)
	}
	fmt.Println(b.PID())
	<-time.After(fakeHelperLife)
	os.Exit(0)
}
