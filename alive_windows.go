package main

// alive can't tell on Windows, so the tree stays open until you quit it.
func alive(pid int) bool { return true }
