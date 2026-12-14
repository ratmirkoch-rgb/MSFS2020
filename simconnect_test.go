package main

import (
	"bytes"
	"io"
	"net"
	"slices"
	"testing"
	"time"
)

func TestDirectRouting(t *testing.T) {
	e, log := recorder()
	var routed []key
	e.route = func(k key) bool { routed = append(routed, k); return true }
	for _, b := range flight {
		id := eventID(b.src)
		if id == 0 {
			t.Fatal("missing event", b.from)
		}
		if !e.handle(b.src, false, false) || !e.handle(b.src, true, false) {
			t.Fatal(b.from)
		}
	}
	if len(*log) != 0 || len(routed) != 12 {
		t.Fatal(routed, *log)
	}
	routed = nil
	e.handle(0x11, false, false)
	e.handle(0x11, false, false)
	e.repeat(e.active[0x11].Add(30 * time.Millisecond))
	e.repeat(e.active[0x11].Add(time.Second))
	e.handle(layer, false, false)
	e.handle(9, false, false)
	e.flush()
	e.repeat(time.Now().Add(time.Second))
	if !slices.Equal(routed, []key{0x11, 0x11}) || !slices.Equal(*log, []stroke{{72, false}, {72, true}}) {
		t.Fatal(routed, *log)
	}
	if e.handle(0x11, false, true) {
		t.Fatal("modifier should bypass flight control")
	}
}

func TestSession(t *testing.T) {
	app, server := net.Pipe()
	defer server.Close()
	server.SetDeadline(time.Now().Add(3 * time.Second))
	updates := make(chan link, 1)
	done := make(chan error, 1)
	go func() { done <- runSession(app, 23, updates) }()
	seq := uint32(0)
	read := func(kind uint32, size int) []byte {
		t.Helper()
		buf := make([]byte, size)
		if _, err := io.ReadFull(server, buf); err != nil {
			t.Fatal(err)
		}
		if little.Uint32(buf) != uint32(size) || little.Uint32(buf[4:]) != 5 || little.Uint32(buf[8:]) != kind|0xf0000000 || little.Uint32(buf[12:]) != seq {
			t.Fatal("bad header", buf[:16])
		}
		seq++
		return buf[16:]
	}
	reply := func(kind uint32, n int) {
		t.Helper()
		buf := make([]byte, n)
		little.PutUint32(buf, uint32(n))
		little.PutUint32(buf[4:], 5)
		little.PutUint32(buf[8:], kind)
		if kind == 15 {
			little.PutUint32(buf[12:], 1)
		}
		for _, part := range [][]byte{buf[:6], buf[6:]} {
			if _, err := server.Write(part); err != nil {
				t.Fatal(err)
			}
		}
	}
	open := read(1, 296)
	if string(open[260:264]) != "\x00HK\x00" || little.Uint32(open[272:]) != 62651 {
		t.Fatal("bad protocol")
	}
	reply(2, 308)
	names := []string{"ELEV_DOWN", "ELEV_UP", "AILERONS_LEFT", "AILERONS_RIGHT", "RUDDER_LEFT", "RUDDER_RIGHT", "CENTER_AILER_RUDDER", "BRAKES", "THROTTLE_INCR", "THROTTLE_DECR", "ELEV_TRIM_DN", "ELEV_TRIM_UP"}
	for i, name := range names {
		b := read(4, 276)
		if little.Uint32(b) != uint32(i+1) || string(bytes.TrimRight(b[4:], "\x00")) != name {
			t.Fatal("bad mapping", i)
		}
	}
	read(0x35, 276)
	if len(updates) != 0 {
		t.Fatal("connected before reply")
	}
	reply(15, 284)
	var l link
	select {
	case l = <-updates:
	case <-time.After(time.Second):
		t.Fatal("no connection")
	}
	if l.pid != 23 || l.queue == nil {
		t.Fatal(l)
	}
	l.queue <- command{4, time.Now().Add(-time.Minute)}
	for i, b := range flight {
		l.queue <- command{eventID(b.src), time.Now()}
		tx := read(5, 36)
		if !bytes.Equal(tx, []byte{0, 0, 0, 0, byte(i + 1), 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 16, 0, 0, 0}) {
			t.Fatal("transmit", tx)
		}
	}
	reply(3, 12)
	select {
	case err := <-done:
		if err != io.EOF {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("missing disconnect")
	}
}

func TestInvalidHandshake(t *testing.T) {
	for _, buf := range [][]byte{{1, 0, 0, 0, 5, 0, 0, 0, 2, 0, 0, 0}, {24, 0, 0, 0, 5, 0, 0, 0, 1, 0, 0, 0, 3, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0}} {
		app, server := net.Pipe()
		go func() { defer server.Close(); io.CopyN(io.Discard, server, 296); server.Write(buf) }()
		if err := runSession(app, 0, make(chan link, 1)); err == nil {
			t.Fatal("accepted malformed response")
		}
	}
}
