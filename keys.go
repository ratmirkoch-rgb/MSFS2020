package main

import "time"

// Set 1 make codes. Bit 8 represents the E0 prefix, including Num Enter.
type key uint16

const (
	space    key = 0x39
	layer    key = 0x29
	lock     key = 0x45
	numEnter key = 0x11c
)

type binding struct {
	src, dst        key
	from, to, label string
}

var flight = []binding{
	{0x11, 0x48, "W", "Num 8", "Нос вниз"},
	{0x1f, 0x50, "S", "Num 2", "Нос вверх"},
	{0x1e, 0x4b, "A", "Num 4", "Крен влево"},
	{0x20, 0x4d, "D", "Num 6", "Крен вправо"},
	{0x10, 0x52, "Q", "Num 0", "Руль влево"},
	{0x12, numEnter, "E", "Num Enter", "Руль вправо"},
	{0x2d, 0x4c, "X", "Num 5", "Центр рулей"},
	{0x39, 0x34, "Space", ".", "Тормоза"},
	{0x13, 0x3d, "R", "F3", "Добавить тягу"},
	{0x21, 0x3c, "F", "F2", "Убавить тягу"},
	{0x2c, 0x47, "Z", "Num 7", "Триммер вниз"},
	{0x2e, 0x4f, "C", "Num 1", "Триммер вверх"},
}
var pad = []binding{
	{0x02, 0x4f, "1", "Num 1", ""}, {0x03, 0x50, "2", "Num 2", ""},
	{0x04, 0x51, "3", "Num 3", ""}, {0x05, 0x4b, "4", "Num 4", ""},
	{0x06, 0x4c, "5", "Num 5", ""}, {0x07, 0x4d, "6", "Num 6", ""},
	{0x08, 0x47, "7", "Num 7", ""}, {0x09, 0x48, "8", "Num 8", ""},
	{0x0a, 0x49, "9", "Num 9", ""}, {0x0b, 0x52, "0", "Num 0", ""},
	{0x0d, 0x4e, "=", "Num +", ""}, {0x0c, 0x4a, "-", "Num −", ""},
	{0x1b, 0x37, "]", "Num ×", ""}, {0x35, 0x135, "/", "Num ÷", ""},
	{0x34, 0x53, ".", "Num .", ""}, {0x1c, numEnter, "Enter", "Num Enter", ""},
	{0x1a, lock, "[", "Num Lock", ""},
}

type engine struct {
	route                              func(key) bool
	active                             map[key]time.Time
	paused, heldLayer, heldToggle, tap bool
	target                             key
	down                               map[key]key
	send                               func(key, bool) bool
	fault                              bool
	last                               string
}

func (e *engine) emit(k key, up bool) {
	if !e.send(k, up) {
		e.fault = true
	}
}
func (e *engine) used(dst key) bool {
	for _, v := range e.down {
		if v == dst {
			return true
		}
	}
	return false
}

// Two physical inputs may hold the same output, e.g. W and Ё+8.
func (e *engine) release(src key) {
	dst := e.down[src]
	delete(e.down, src)
	if !e.used(dst) {
		e.emit(dst, true)
	}
}
func (e *engine) repeat(now time.Time) {
	for k, since := range e.active {
		if eventID(k) > 6 && k != 0x2d && now.Sub(since) >= 115*time.Millisecond {
			e.route(k)
			e.active[k] = now.Add(-45 * time.Millisecond)
		}
	}
}
func (e *engine) flush() {
	clear(e.active)
	for k := range e.down {
		e.release(k)
	}
	e.heldLayer = false
	e.heldToggle = false
	e.tap = false
}
func (e *engine) toggle() {
	e.flush()
	e.paused = !e.paused
	e.last = ""
	e.target = 0
}

// The return value tells the hook whether to suppress the physical event.
func (e *engine) handle(k key, up, modified bool) bool {
	if k == layer {
		if up {
			if e.tap {
				e.emit(layer, false)
				e.emit(layer, true)
			}
			e.tap = false
		} else if !e.heldLayer {
			e.tap = true
		}
		e.heldLayer = !up
		return true
	}
	if !up {
		e.tap = false
	}
	if k == space && e.heldToggle {
		if up {
			e.heldToggle = false
		}
		return true
	}
	if k == space && e.heldLayer && !up && e.down[k] == 0 {
		e.toggle()
		e.heldToggle = true
		e.heldLayer = true
		return true
	}
	if e.paused {
		return false
	}
	if _, ok := e.active[k]; ok {
		if up {
			delete(e.active, k)
		}
		return true
	}
	if dst, ok := e.down[k]; ok {
		if up {
			e.release(k)
		} else if dst != lock {
			e.emit(dst, false)
		}
		return true
	}
	if up || (modified && !e.heldLayer) {
		return false
	}
	table := flight
	if e.heldLayer {
		table = pad
	}
	for _, b := range table {
		if b.src != k {
			continue
		}
		if !e.heldLayer && e.route != nil && e.route(k) {
			if e.active == nil {
				e.active = make(map[key]time.Time)
			}
			e.active[k] = time.Now()
			return true
		}
		if e.down == nil {
			e.down = make(map[key]key)
		}
		first := !e.used(b.dst)
		e.down[k] = b.dst
		e.target = b.dst
		e.last = b.from + "  →  " + b.to
		if e.heldLayer {
			e.last = "Ё + " + e.last
		}
		// SendInput can dispatch another hook callback before returning.
		if first {
			e.emit(b.dst, false)
		}
		return true
	}
	return false
}
