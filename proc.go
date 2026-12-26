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

// children lists every process's children, or nothing where there's no ps.
func children() map[int][]int {
	out, _ := exec.Command("ps", "-axo", "pid=,ppid=").Output()
	return parseChildren(string(out))
}

func parseChildren(ps string) map[int][]int {
	kids := map[int][]int{}
	for _, ln := range strings.Split(ps, "\n") {
		f := strings.Fields(ln)
		if len(f) != 2 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 == nil && err2 == nil {
			kids[ppid] = append(kids[ppid], pid)
		}
	}
	return kids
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

// envOf returns one environment variable of another process of this user, or
// "" when it can't tell. Linux reads /proc; a Mac asks ps, which prints the
// environment after the command.
func envOf(pid int, key string) string {
	if runtime.GOOS == "linux" {
		data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "environ"))
		if err != nil {
			return ""
		}
		for _, kv := range strings.Split(string(data), "\x00") {
			if k, v, ok := strings.Cut(kv, "="); ok && k == key {
				return v
			}
		}
		return ""
	}
	out, err := exec.Command("ps", "eww", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	for _, f := range strings.Fields(string(out)) {
		if v, ok := strings.CutPrefix(f, key+"="); ok {
			return v
		}
	}
	return ""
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
