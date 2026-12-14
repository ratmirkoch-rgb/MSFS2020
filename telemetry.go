package main

import (
	"fmt"
	"math"
	"time"
)

// Read the user aircraft's inputs from the simulator. A successful write to
// the pipe says nothing about the effect of an event on the aircraft.
var inputs = [...]struct{ name, unit string }{
	{"ELEVATOR POSITION", "Position"},
	{"AILERON POSITION", "Position"},
	{"RUDDER POSITION", "Position"},
	{"AUTOPILOT MASTER", "Bool"},
	{"SIM ON GROUND", "Bool"},
}

const inputDefinition = 100

type sample struct {
	pos               [3]float64
	autopilot, ground bool
	at                time.Time
}

func (c *client) observe() error {
	c.firstObserver = c.serial
	for _, field := range inputs {
		b := make([]byte, 528)
		little.PutUint32(b, inputDefinition)
		copy(b[4:], field.name)
		copy(b[260:], field.unit)
		little.PutUint32(b[516:], 4) // FLOAT64
		little.PutUint32(b[524:], 0xffffffff)
		if err := c.write(0x0c, b); err != nil {
			return err
		}
	}
	request := make([]byte, 32)
	little.PutUint32(request, inputDefinition)
	little.PutUint32(request[4:], inputDefinition)
	little.PutUint32(request[12:], 3) // SIM_FRAME
	little.PutUint32(request[24:], 1) // every other frame
	return c.write(0x0e, request)
}
func parseSample(data []byte) (sample, bool) {
	if len(data) < 28+8*len(inputs) || little.Uint32(data) != inputDefinition ||
		little.Uint32(data[8:]) != inputDefinition || little.Uint32(data[24:]) != uint32(len(inputs)) {
		return sample{}, false
	}
	var v [len(inputs)]float64
	for i := range v {
		v[i] = math.Float64frombits(little.Uint64(data[28+8*i:]))
		if math.IsNaN(v[i]) || math.IsInf(v[i], 0) {
			return sample{}, false
		}
	}
	s := sample{autopilot: v[3] != 0, ground: v[4] != 0, at: time.Now()}
	copy(s.pos[:], v[:3])
	return s, true
}

type feedback struct {
	latest        sample
	axis          int
	from, peak    float64
	started, last time.Time
	count         int
}

func (f *feedback) start(axis int, now time.Time) {
	if f.axis != axis || now.Sub(f.last) > 300*time.Millisecond {
		f.axis = axis
		f.peak = 0
		f.started = now
		f.count = 0
		if now.Sub(f.latest.at) < time.Second {
			f.from = f.latest.pos[axis]
			f.count = 1
		}
	}
	f.last = now
}
func (f *feedback) read(s sample) {
	f.latest = s
	if f.last.IsZero() || s.at.Before(f.started) || s.at.Sub(f.last) > 200*time.Millisecond {
		return
	}
	if f.count == 0 {
		f.from = s.pos[f.axis]
	}
	f.count++
	f.peak = math.Max(f.peak, math.Abs(s.pos[f.axis]-f.from))
}
func (f feedback) label() string {
	if f.last.IsZero() {
		return "Удерживайте A в кабине 1 с, затем вернитесь сюда."
	}
	if f.count < 2 {
		return "Нет данных об отклонении от MSFS"
	}
	name := [...]string{"Руль высоты", "Элероны", "Руль направления"}[f.axis]
	return fmt.Sprintf("%s  •  изменение по данным MSFS: %.1f п. п.", name, 100*f.peak)
}
