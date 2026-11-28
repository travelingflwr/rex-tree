package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// parentOf returns a process's parent, or 0 when it can't tell. Linux and
// WSL read /proc; a Mac asks ps.
func parentOf(pid int) int {
	if runtime.GOOS == "linux" {
		data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
		if err != nil {
			return 0
		}
		// The command name is in parentheses and may hold spaces.
		s := string(data)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			return 0
		}
		f := strings.Fields(s[i+1:]) // state, ppid, ...
		if len(f) < 2 {
			return 0
		}
		ppid, _ := strconv.Atoi(f[1])
		return ppid
	}
	out, err := exec.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0
	}
	ppid, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return ppid
}

// rexVars are the variables a Rex pane sets.
var rexVars = []string{"REX_BLOCK", "REX_SESSION", "REX_SERVER"}

// adoptRexEnv fills in the Rex pane's variables from a parent process when
// this one doesn't have them. A program running in a Rex pane may start
// shells without them (T3 Code does), but its own process still has them.
// It needs /proc, so it only works on Linux and WSL.
func adoptRexEnv() {
	if os.Getenv("REX_BLOCK") != "" || runtime.GOOS != "linux" {
		return
	}
	pid := os.Getppid()
	for i := 0; i < 64 && pid > 1; i++ {
		data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "environ"))
		if err != nil {
			return
		}
		found := false
		for _, kv := range strings.Split(string(data), "\x00") {
			k, v, ok := strings.Cut(kv, "=")
			if ok && v != "" && slices.Contains(rexVars, k) {
				if os.Getenv(k) == "" {
					os.Setenv(k, v)
				}
				found = true
			}
		}
		if found {
			return
		}
		pid = parentOf(pid)
	}
}

// isWSL reports whether this is Linux running under Windows.
func isWSL() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	data, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return strings.Contains(strings.ToLower(string(data)), "microsoft")
}
