package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

// The event IDs are private to this connection. Only unmodified flight keys
// are routed here. A NumPad chord must retain its ordinary keyboard meaning.
var events = []struct {
	src  key
	name string
}{
	{0x11, "ELEV_DOWN"}, {0x1f, "ELEV_UP"},
	{0x1e, "AILERONS_LEFT"}, {0x20, "AILERONS_RIGHT"},
	{0x10, "RUDDER_LEFT"}, {0x12, "RUDDER_RIGHT"},
	{0x2d, "CENTER_AILER_RUDDER"}, {space, "BRAKES"},
	{0x13, "THROTTLE_INCR"}, {0x21, "THROTTLE_DECR"},
	{0x2c, "ELEV_TRIM_DN"}, {0x2e, "ELEV_TRIM_UP"},
}

func eventID(k key) uint32 {
	for i, event := range events {
		if event.src == k {
			return uint32(i + 1)
		}
	}
	return 0
}

type transport interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}
type command struct {
	id    uint32
	at    time.Time
	value int32
}
type link struct {
	queue   chan command
	status  string
	pid     uint32
	samples chan sample
}
type client struct {
	conn          transport
	serial        uint32
	firstObserver uint32
}

var little = binary.LittleEndian

// SimConnect protocol v5 (MSFS 2020). All sizes include the header.
func (c *client) write(function uint32, payload []byte) error {
	buf := make([]byte, 16+len(payload))
	little.PutUint32(buf, uint32(len(buf)))
	little.PutUint32(buf[4:], 5)
	little.PutUint32(buf[8:], 0xf0000000|function)
	little.PutUint32(buf[12:], c.serial)
	c.serial++
	copy(buf[16:], payload)
	if err := c.conn.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}
	n, err := c.conn.Write(buf)
	if err == nil && n != len(buf) {
		err = io.ErrShortWrite
	}
	return err
}
func (c *client) read() (uint32, []byte, error) {
	var head [12]byte
	if _, err := io.ReadFull(c.conn, head[:]); err != nil {
		return 0, nil, err
	}
	n := little.Uint32(head[:])
	if n < 12 || n > 65536 {
		return 0, nil, errors.New("invalid SimConnect packet")
	}
	data := make([]byte, n-12)
	if _, err := io.ReadFull(c.conn, data); err != nil {
		return 0, nil, err
	}
	kind := little.Uint32(head[8:])
	switch kind {
	case 1:
		if len(data) >= 12 {
			// An unsupported optional telemetry field must not disable input.
			packet := little.Uint32(data[4:])
			if c.firstObserver != 0 && packet >= c.firstObserver && packet <= c.firstObserver+uint32(len(inputs)) {
				return 0, nil, nil
			}
			return 0, nil, fmt.Errorf("SimConnect #%d, пакет %d", little.Uint32(data), little.Uint32(data[4:]))
		}
		return 0, nil, errors.New("SimConnect exception")
	case 3:
		return 0, nil, io.EOF
	}
	return kind, data, nil
}
func named(id uint32, name string) []byte {
	data := make([]byte, 260)
	little.PutUint32(data, id)
	copy(data[4:], name)
	return data
}
func (c *client) handshake() error {
	if err := c.conn.SetDeadline(time.Now().Add(6 * time.Second)); err != nil {
		return err
	}
	hello := make([]byte, 280)
	copy(hello, "M86 Flight")
	copy(hello[261:], "HK")
	little.PutUint32(hello[264:], 11)
	little.PutUint32(hello[272:], 62651)
	little.PutUint32(hello[276:], 3)
	if err := c.write(1, hello); err != nil {
		return err
	}
	typ, data, err := c.read()
	if err != nil {
		return err
	}
	if typ != 2 || len(data) < 296 {
		return errors.New("expected SimConnect OPEN")
	}
	for i, e := range events {
		if err := c.write(4, named(uint32(i+1), e.name)); err != nil {
			return err
		}
	}
	for i, axis := range axes {
		if err := c.write(4, named(uint32(len(events)+1+i), axis.event)); err != nil {
			return err
		}
	}
	// Wait for a reply sent after the event registrations, so asynchronous
	// registration errors cannot be mistaken for a successful connection.
	if err := c.write(0x35, named(1, "Sim")); err != nil {
		return err
	}
	for {
		typ, data, err = c.read()
		if err != nil {
			return err
		}
		if typ == 15 && len(data) >= 8 && little.Uint32(data) == 1 {
			return c.conn.SetDeadline(time.Time{})
		}
	}
}
func (c *client) transmit(id uint32, value int32) error {
	// USER object, zero event data, HIGHEST priority, GROUPID_IS_PRIORITY.
	data := make([]byte, 20)
	little.PutUint32(data[4:], id)
	little.PutUint32(data[8:], uint32(value))
	little.PutUint32(data[12:], 1)
	little.PutUint32(data[16:], 16)
	return c.write(5, data)
}

func runSession(conn transport, pid uint32, updates chan<- link) error {
	defer conn.Close()
	c := client{conn: conn}
	if err := c.handshake(); err != nil {
		return err
	}
	if err := c.observe(); err != nil {
		return err
	}
	samples := make(chan sample, 32)
	commands := make(chan command, 32)
	updates <- link{commands, "SimConnect подключён", pid, samples}
	ended := make(chan error, 1)
	go func() {
		for {
			kind, data, err := c.read()
			if kind == 8 {
				if s, ok := parseSample(data); ok {
					select {
					case samples <- s:
					default:
					}
				}
			}
			if err != nil {
				ended <- err
				return
			}
		}
	}()
	for {
		select {
		case err := <-ended:
			return err
		case cmd := <-commands:
			// Do not replay stale input if the simulator stalled.
			if time.Since(cmd.at) < 180*time.Millisecond || (cmd.id > uint32(len(events)) && cmd.value == 0) {
				if err := c.transmit(cmd.id, cmd.value); err != nil {
					return err
				}
			}
		}
	}
}
