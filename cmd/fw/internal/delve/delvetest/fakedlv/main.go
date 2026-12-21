// Command fakedlv stands in for dlv in tests: it prints Delve's listening line,
// serves a scripted RPC API and owns a real child process as the "debuggee",
// so tests can prove sessions stop both by PID.
//
// FW_FAKE_DLV_SCRIPT holds the delvetest.Script JSON; FW_FAKE_DLV_ARGS names a
// file that receives the command line.
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/delve/delvetest"
)

func main() {
	if os.Getenv("FW_FAKE_DLV_DEBUGGEE") == "1" {
		// The debuggee: lives until killed.
		time.Sleep(time.Hour)
		return
	}
	var script delvetest.Script
	if raw := os.Getenv("FW_FAKE_DLV_SCRIPT"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &script); err != nil {
			fmt.Fprintln(os.Stderr, "fakedlv: bad script:", err)
			os.Exit(2)
		}
	}
	if path := os.Getenv("FW_FAKE_DLV_ARGS"); path != "" {
		b, _ := json.Marshal(os.Args[1:])
		_ = os.WriteFile(path, b, 0o600)
	}
	if script.LaunchError != "" {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			fmt.Fprintln(os.Stderr, "fakedlv:", err)
			os.Exit(2)
		}
		addr := ln.Addr().String()
		_ = ln.Close()
		fmt.Println("API server listening at: " + addr)
		fmt.Println(script.LaunchError)
		os.Exit(1)
	}
	child := exec.Command(os.Args[0])
	child.Env = append(os.Environ(), "FW_FAKE_DLV_DEBUGGEE=1")
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "fakedlv: start debuggee:", err)
		os.Exit(2)
	}
	script.DebuggeePID = child.Process.Pid

	srv := delvetest.New(script)
	srv.OnDie = func() { os.Exit(3) }
	srv.OnDetach = func(kill bool) {
		if script.IgnoreDetach {
			return
		}
		if kill {
			_ = child.Process.Kill()
		}
		go func() {
			time.Sleep(50 * time.Millisecond)
			os.Exit(0)
		}()
	}
	addr, err := srv.Listen()
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakedlv:", err)
		os.Exit(2)
	}
	fmt.Println("Warning: fake dlv for tests")
	fmt.Println("API server listening at: " + addr)
	select {}
}
