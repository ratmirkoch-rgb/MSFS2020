package main

import "time"

// Each opposed pair drives one absolute input. Send a neutral position
// only for an axis we drove, leaving unrelated controllers untouched.
var axes = [...]struct {
	minus, plus key
	event       string
}{
	{0x11, 0x1f, "ELEVATOR_SET"},
	{0x1e, 0x20, "AILERON_SET"},
	{0x10, 0x12, "RUDDER_SET"},
}

type axisDriver struct {
	sent [3]int32
	last [3]time.Time
}

func (d *axisDriver) update(held map[key]time.Time, now time.Time, send func(int, int32) bool) {
	for i, a := range axes {
		left, right := held[a.minus], held[a.plus]
		var value int32
		if left.IsZero() != right.IsZero() {
			since, sign := right, int32(1)
			if right.IsZero() {
				since, sign = left, -1
			}
			ms := max(0, min(900, now.Sub(since).Milliseconds()))
			value = sign * (3000 + int32(ms*13383/900))
		}
		if value == d.sent[i] && (value == 0 || now.Sub(d.last[i]) < 45*time.Millisecond) {
			continue
		}
		if send(i, value) {
			d.sent[i] = value
			d.last[i] = now
		}
	}
}

// If the Windows hook consumed the key, GetAsyncKeyState may never
// signal it. Only poll keys that were not already handled by the hook.
type backupInput map[key]bool

func (p backupInput) scan(e *engine, held func(key) bool, modified bool) {
	for _, b := range flight {
		k := b.src
		if p[k] {
			if !held(k) {
				delete(p, k)
				e.handle(k, true, false)
			}
			continue
		}
		if e.paused || modified || e.heldLayer || e.heldToggle || !e.active[k].IsZero() || e.down[k] != 0 || !held(k) {
			continue
		}
		if e.handle(k, false, false) {
			p[k] = true
		}
	}
}
