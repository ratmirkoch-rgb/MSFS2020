package main

import (
	"slices"
	"testing"
)

type stroke struct {
	k  key
	up bool
}

func recorder() (*engine, *[]stroke) {
	var log []stroke
	return &engine{send: func(k key, up bool) bool { log = append(log, stroke{k, up}); return true }}, &log
}
func TestBindings(t *testing.T) {
	for n, targets := range [][]key{
		{0x48, 0x50, 0x4b, 0x4d, 0x52, 0x11c, 0x4c, 0x34, 0x3d, 0x3c, 0x47, 0x4f},
		{0x4f, 0x50, 0x51, 0x4b, 0x4c, 0x4d, 0x47, 0x48, 0x49, 0x52, 0x4e, 0x4a, 0x37, 0x135, 0x53, 0x11c, 0x45},
	} {
		table := [][]binding{flight, pad}[n]
		if len(table) != len(targets) {
			t.Fatal("wrong mapping count")
		}
		for i, b := range table {
			t.Run(b.from+"-"+b.to, func(t *testing.T) {
				e, log := recorder()
				if n == 1 {
					e.handle(layer, false, true)
				}
				if !e.handle(b.src, false, n == 1) {
					t.Fatal("source not suppressed")
				}
				if n == 1 {
					e.handle(layer, true, true)
				}
				if !e.handle(b.src, true, true) {
					t.Fatal("release not suppressed")
				}
				want := []stroke{{targets[i], false}, {targets[i], true}}
				if !slices.Equal(*log, want) || len(e.down) != 0 {
					t.Fatalf("got %v, want %v", *log, want)
				}
			})
		}
	}
}
func TestChordsAndFocus(t *testing.T) {
	e, log := recorder()
	if e.handle(0x11, false, true) || e.handle(0x22, false, false) {
		t.Fatal("unexpected remap")
	}
	e.handle(0x11, false, false)
	e.handle(0x20, false, false)
	e.handle(layer, false, false)
	e.handle(9, false, false)
	e.handle(0x11, true, false)
	if len(*log) != 2 || !e.used(0x48) {
		t.Fatal("lost shared Num 8")
	}
	e.handle(9, true, false)
	e.flush()
	if !slices.Equal(*log, []stroke{{72, false}, {77, false}, {72, true}, {77, true}}) || e.heldLayer {
		t.Fatal(*log)
	}
}
func TestPauseAndRepeat(t *testing.T) {
	e, log := recorder()
	e.handle(0x11, false, false)
	e.handle(layer, false, false)
	e.handle(space, false, false)
	e.handle(layer, false, false)
	e.handle(space, false, false)
	e.handle(space, true, false)
	e.handle(layer, true, false)
	if !e.paused || len(*log) != 2 || e.handle(0x11, false, false) {
		t.Fatal("pause")
	}
	e.handle(layer, false, false)
	e.handle(space, false, false)
	e.handle(space, true, false)
	e.handle(layer, true, false)
	e.handle(layer, false, false)
	for range 4 {
		e.handle(0x1a, false, false)
	}
	e.flush()
	if len(*log) != 4 || e.paused {
		t.Fatal("lock repeat", *log)
	}
}
func TestInputFailure(t *testing.T) {
	e := engine{send: func(key, bool) bool { return false }}
	e.handle(0x11, false, false)
	if !e.fault {
		t.Fatal("missing error")
	}
}

func TestLayerTap(t *testing.T) {
	e, log := recorder()
	e.handle(layer, false, false)
	e.handle(layer, false, false)
	e.handle(layer, true, false)
	if !slices.Equal(*log, []stroke{{layer, false}, {layer, true}}) {
		t.Fatal(*log)
	}
}

func TestReentrantRelease(t *testing.T) {
	e := engine{}
	var sequence []stroke
	e.send = func(k key, up bool) bool {
		sequence = append(sequence, stroke{k, up})
		if !up {
			e.handle(0x11, true, false)
		}
		return true
	}
	e.handle(0x11, false, false)
	if len(e.down) != 0 || !slices.Equal(sequence, []stroke{{72, false}, {72, true}}) {
		t.Fatal(sequence)
	}
}
