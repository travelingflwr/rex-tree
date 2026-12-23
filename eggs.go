package main

// Easter eggs, after Plumage's. Rare, quiet, and never over something that
// wants you. REXTREE_EGGS=0 turns them off.

import (
	"math/rand"
	"os"
	"strconv"
	"strings"
	"time"
)

func eggsOn() bool { return os.Getenv("REXTREE_EGGS") != "0" }

// sayCount writes a count. Wizards never say the number between seven and
// nine (it calls up Bel-Shamharoth), so that one is written the safe way.
func sayCount(n int) string {
	if n == 8 && eggsOn() {
		return "7+1"
	}
	return strconv.Itoa(n)
}

// lucky is true about once in odds for n, the same each time for the same n.
func lucky(n int64, odds int64) bool {
	if !eggsOn() || odds <= 0 {
		return false
	}
	x := (n*7919 + odds*104729 + 12345) % 2147483629
	x = (x * 48271) % 2147483647
	return x%odds == 0
}

func today() int64 { return time.Now().Unix() / 86400 }

var emptySayings = []string{
	"These aren't the droids you're looking for.",
	"It is pitch black. You are likely to be eaten by a grue.",
	"None more black.",
	"Great A'Tuin swims on. Nothing else stirs.",
	"Quiet. Too quiet.",
	"Nobody here but us chickens.",
	"In space, no one can hear you idle.",
}

// days have their own line, shown when the tree opens on one.
var days = map[string]string{
	"03-14": "Happy Pi Day: 3.14159…",
	"05-04": "May the Fourth be with you.",
	"05-25": "Towel Day. Don't panic.",
	"09-19": "Arr. Talk Like a Pirate Day, matey.",
	"10-21": "Great Scott! It's Back to the Future Day.",
	"10-31": "It is pitch black. Happy Halloween, from the grue.",
	"11-11": "11/11: Nigel Tufnel Day. This one goes to eleven.",
	"12-25": "Happy Hogswatch. The Hogfather is on his rounds.",
	"12-31": "Auld lang syne. Same procedure as every year.",
}

func dayLine(t time.Time) string {
	if !eggsOn() {
		return ""
	}
	return days[t.Format("01-02")]
}

// konami is the code; the tree listens for it.
var konami = []string{"up", "up", "down", "down", "left", "right", "left", "right", "b", "a"}

// heard remembers a key, and says whether it finished the code. When the
// keys so far are the code but its last two, b and a are the code's, not
// the tree's: swallow is true for them.
func (a *app) heard(k string) (done, swallow bool) {
	if !eggsOn() || k == "click" || k == "rclick" || strings.HasPrefix(k, "wheel") {
		return false, false
	}
	a.keys = append(a.keys, k)
	if len(a.keys) > len(konami) {
		a.keys = a.keys[len(a.keys)-len(konami):]
	}
	match := func(n int) bool { // the last n keys are the code's first n
		if len(a.keys) < n {
			return false
		}
		for i, key := range a.keys[len(a.keys)-n:] {
			if key != konami[i] {
				return false
			}
		}
		return true
	}
	switch {
	case match(len(konami)):
		a.keys = nil
		return true, true
	case k == "b" && match(len(konami)-1), k == "a" && match(len(konami)-1):
		return false, true
	}
	return false, false
}

var rainbow = []string{"31", "33", "32", "36", "34", "35"}

// rainbowStyle is the color of row i while the code's rainbow lasts.
func (a *app) rainbowStyle(i int) string {
	return rainbow[(i+int(time.Now().UnixMilli()/150))%len(rainbow)]
}

// --- The rain ---

var rainChars = []rune("ｱｲｳｴｵｶｷｸｹｺｻｼｽｾｿﾀﾁﾂﾃﾄﾅﾆﾇﾈﾉﾊﾋﾌﾍﾎﾏﾐﾑﾒﾓﾔﾕﾖﾗﾘﾙﾚﾛﾜﾝ0123456789Z:.\"=*+-<>¦|")

// maybeRain starts the digital rain, now and then: after ten quiet minutes,
// when no agent wants you, about once an hour. A key stops it.
func (a *app) maybeRain(now time.Time) {
	if !eggsOn() || !a.rainUntil.IsZero() || now.Sub(a.lastKey) < 10*time.Minute || a.wantsYou() {
		return
	}
	if rand.Intn(72000) == 0 { // ticks of 50 ms: about one an hour
		a.rain(4 * time.Second)
	}
}

func (a *app) rain(d time.Duration) {
	a.rainUntil, a.rainSeed = time.Now().Add(d), rand.Int63n(1000)+1
}

// wantsYou is true when another agent needs you or is in trouble.
func (a *app) wantsYou() bool {
	for _, g := range a.others() {
		if st := g.shownState(); st == "blocked" || st == "error" {
			return true
		}
	}
	return false
}

func (a *app) rainLines() []string {
	h, w := a.h, a.w
	tick := int64(time.Since(a.rainUntil.Add(-10*time.Second)) / (80 * time.Millisecond))
	hash := func(x, y int64) int64 { return ((x*7919 + y*104729 + a.rainSeed*31) % 2147483629 * 48271) % 2147483647 }
	out := make([]string, h)
	for y := 0; y < h; y++ {
		var b strings.Builder
		last := ""
		for x := 0; x < w; x++ {
			speed := hash(int64(x), 1)%3 + 1
			length := hash(int64(x), 2)%12 + 4
			head := (tick*speed + hash(int64(x), 3)) % (int64(h) + length)
			d := head - int64(y)
			ch, st := " ", ""
			if d >= 0 && d < length {
				ch = string(rainChars[hash(int64(x*h+y), tick/2)%int64(len(rainChars))])
				switch {
				case d == 0:
					st = "1;97"
				case d < length/2:
					st = "32"
				default:
					st = "2;32"
				}
			}
			if st != last {
				if st == "" {
					b.WriteString("\x1b[0m")
				} else {
					b.WriteString("\x1b[0;" + st + "m")
				}
				last = st
			}
			b.WriteString(ch)
		}
		out[y] = b.String()
	}
	return out
}
