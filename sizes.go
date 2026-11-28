package main

import (
	"io/fs"
	"path/filepath"
	"time"
)

// Folder sizes are added up in the background, at most two at a time, and
// again after sizeTTL while the folder shows.
const sizeTTL = 30 * time.Second

type dirSize struct {
	size int64
	at   time.Time
}

type sizeResult struct {
	path string
	size int64
}

var sizeSlots = make(chan struct{}, 2)

// dirSize returns a folder's size if it's known, and starts adding it up
// when it's missing or old.
func (a *app) dirSize(p string) (int64, bool) {
	d, ok := a.sizes[p]
	if (!ok || time.Since(d.at) > sizeTTL) && !a.sizing[p] {
		a.sizing[p] = true
		go func() {
			sizeSlots <- struct{}{}
			defer func() { <-sizeSlots }()
			a.sizeCh <- sizeResult{p, walkSize(p)}
		}()
	}
	return d.size, ok
}

// walkSize adds up the files under a folder, without following links. It
// stops counting after 200,000 entries.
func walkSize(dir string) int64 {
	var total int64
	n := 0
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if n++; n > 200000 {
			return filepath.SkipAll
		}
		if !d.IsDir() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}
