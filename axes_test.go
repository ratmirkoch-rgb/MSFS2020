package main

import (
	"slices"
	"testing"
	"time"
)

func TestAxisControl(t *testing.T) {
	for i, axis := range axes {
		var d axisDriver
		var out []int32
		now := time.Now()
		down := map[key]time.Time{axis.minus: now}
		push := func(j int, v int32) bool {
			if i != j {
				t.Fatal("unrelated axis")
			}
			out = append(out, v)
			return true
		}
		d.update(down, now, push)
		d.update(down, now.Add(time.Second), push)
		down[axis.plus] = now
		d.update(down, now.Add(time.Second), push)
		delete(down, axis.minus)
		d.update(down, now.Add(time.Second), push)
		clear(down)
		d.update(down, now.Add(time.Second), push)
		d.update(down, now.Add(time.Second), push)
		if !slices.Equal(out, []int32{-3000, -16383, 0, 16383, 0}) {
			t.Fatal(out)
		}
	}
}
func TestPollRecoversMissingKeyDown(t *testing.T) {
	e, log := recorder()
	var routed []key
	e.route = func(k key) bool { routed = append(routed, k); return true }
	p := make(backupInput)
	state := map[key]bool{0x11: true, 0x1e: true}
	held := func(k key) bool { return state[k] }
	e.handle(0x11, false, false)
	p.scan(e, held, true)
	p.scan(e, held, false)
	p.scan(e, held, false)
	if len(*log) != 0 || !slices.Equal(routed, []key{0x11, 0x1e}) || p[0x11] || !p[0x1e] {
		t.Fatal("missed or doubled input", routed)
	}
	clear(state)
	p.scan(e, held, true)
	if len(p) != 0 || len(e.active) != 1 {
		t.Fatal("release")
	}
	e.flush()
	e.paused = true
	state[0x11] = true
	p.scan(e, held, false)
	if len(e.active) != 0 {
		t.Fatal("paused")
	}
}
func TestReadback(t *testing.T) {
	now := time.Now()
	f := feedback{}
	f.read(sample{at: now})
	f.start(1, now)
	f.read(sample{pos: [3]float64{1, -.5, 1}, at: now.Add(60 * time.Millisecond)})
	f.read(sample{at: now.Add(120 * time.Millisecond)})
	f.read(sample{pos: [3]float64{0, 1, 0}, at: now.Add(time.Second)})
	if f.peak != .5 || f.count != 3 {
		t.Fatal(f)
	}
	f.start(1, now.Add(5*time.Second))
	if f.count != 0 || f.peak != 0 {
		t.Fatal("stale reading")
	}
	if _, ok := parseSample([]byte{1, 2}); ok {
		t.Fatal("short frame")
	}
}
