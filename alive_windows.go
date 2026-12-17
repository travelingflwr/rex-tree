package main

import "os/exec"

// alive can't tell on Windows, so the tree stays open until you quit it.
func alive(pid int) bool { return true }

// detach does nothing on Windows.
func detach(cmd *exec.Cmd) {}
