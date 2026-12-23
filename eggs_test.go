package main

import "testing"

func TestSayCount(t *testing.T) {
	if sayCount(8) != "7+1" || sayCount(7) != "7" || sayCount(9) != "9" {
		t.Error("wizards don't say eight, and nothing else changes")
	}
	t.Setenv("REXTREE_EGGS", "0")
	if sayCount(8) != "8" || lucky(1, 1) {
		t.Error("REXTREE_EGGS=0 turns the eggs off")
	}
}

func TestKonami(t *testing.T) {
	a := &app{}
	var done, swallowed int
	for _, k := range []string{"j", "up", "up", "down", "down", "left", "right", "left", "right", "b", "a"} {
		d, s := a.heard(k)
		if d {
			done++
		}
		if s {
			swallowed++
		}
	}
	if done != 1 || swallowed != 2 {
		t.Errorf("the code: done %d (want 1), swallowed %d (want b and a: 2)", done, swallowed)
	}
	if d, s := a.heard("b"); d || s {
		t.Error("a b on its own is the tree's")
	}
}

func TestLucky(t *testing.T) {
	hits := 0
	for d := int64(0); d < 4000; d++ {
		if lucky(d, 4) {
			hits++
		}
	}
	if hits < 700 || hits > 1300 || lucky(5, 4) != lucky(5, 4) {
		t.Errorf("lucky should be about one in four and steady: %d of 4000", hits)
	}
}
