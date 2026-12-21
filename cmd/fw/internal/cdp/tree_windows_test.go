package cdp

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// watchProcess returns a function reporting whether the process that has pid
// now is still running. It holds a handle, so a reused PID cannot mislead it.
func watchProcess(t *testing.T, pid int) func() bool {
	t.Helper()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return func() bool { return false }
	}
	t.Cleanup(func() { _ = windows.CloseHandle(h) })
	return func() bool {
		event, err := windows.WaitForSingleObject(h, 0)
		return err != nil || event != windows.WAIT_OBJECT_0
	}
}

// createdAt returns when the process was created, or 0 if it cannot be read.
func createdAt(pid uint32) int64 {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return 0
	}
	return created.Nanoseconds()
}

// descendants lists the processes started by pid, directly or not, from a
// system snapshot. It does not ask the job, so it can show what the job misses.
func descendants(t *testing.T, pid int) []int {
	t.Helper()
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatalf("snapshot the processes: %v", err)
	}
	defer windows.CloseHandle(snapshot)
	children := map[uint32][]uint32{}
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		children[entry.ParentProcessID] = append(children[entry.ParentProcessID], entry.ProcessID)
	}
	var found []int
	for queue := []uint32{uint32(pid)}; len(queue) > 0; queue = queue[1:] {
		born := createdAt(queue[0])
		for _, child := range children[queue[0]] {
			// A process older than its "parent" only shares a reused PID.
			if at := createdAt(child); born != 0 && at >= born {
				found = append(found, int(child))
				queue = append(queue, child)
			}
		}
	}
	return found
}

// holdProfile keeps a file in the profile open, which stops its removal.
func holdProfile(t *testing.T, profile string) (release func()) {
	t.Helper()
	f, err := os.Create(filepath.Join(profile, "held"))
	if err != nil {
		t.Fatalf("create the held file: %v", err)
	}
	release = func() { _ = f.Close() }
	t.Cleanup(release)
	return release
}

// The job kills its processes when its last handle closes, so a dev server that
// is killed takes its browsers and their helpers with it.
func TestKilledLauncherTakesItsBrowserAlong(t *testing.T) {
	root := t.TempDir()
	helpers := useFakeHelpers(t)
	launcher := exec.Command(os.Args[0])
	launcher.Env = append(os.Environ(), fakeLauncherEnv+"="+root)
	out, err := launcher.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := launcher.Start(); err != nil {
		t.Fatalf("start the launcher: %v", err)
	}
	t.Cleanup(func() { _ = launcher.Process.Kill() })
	if _, err := bufio.NewReader(out).ReadString('\n'); err != nil {
		t.Fatalf("wait for the launcher: %v", err)
	}
	procs := helpers()
	assertRunning(t, procs, fakeHelperDepth)
	all := descendants(t, launcher.Process.Pid)
	if len(all) < fakeHelperDepth+1 {
		t.Fatalf("got descendants %v, want the browser and %d helpers", all, fakeHelperDepth)
	}
	for _, pid := range all {
		procs[pid] = watchProcess(t, pid)
	}

	if err := launcher.Process.Kill(); err != nil {
		t.Fatalf("kill the launcher: %v", err)
	}
	_ = launcher.Wait()
	waitStopped(t, procs)
	if got := CleanStaleProfiles(root); got != 1 {
		t.Errorf("got %d stale profiles removed, want 1", got)
	}
}

// freeze suspends a process of a browser this test launched, standing for a
// helper that is stuck and will not exit by itself.
func freeze(t *testing.T, pid int) {
	t.Helper()
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return // it has already exited
	}
	t.Cleanup(func() {
		_ = windows.TerminateProcess(h, 1) // no-op unless the test failed
		_ = windows.CloseHandle(h)
	})
	suspend := windows.NewLazySystemDLL("kernel32.dll").NewProc("SuspendThread")
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		t.Fatalf("snapshot the threads: %v", err)
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID != uint32(pid) {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			continue // the thread has ended
		}
		_, _, _ = suspend.Call(uintptr(thread))
		_ = windows.CloseHandle(thread)
	}
}
