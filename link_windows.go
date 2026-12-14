//go:build windows && amd64

package main

import (
	"encoding/binary"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var updates = make(chan link, 4)
var sim link
var started, keyboardOnly bool
var gameStatus string
var display feedback
var driver axisDriver
var fallback = make(backupInput)

func drive(now time.Time) {
	if sim.queue == nil {
		return
	}
	driver.update(controls.active, now, func(i int, value int32) bool {
		select {
		case sim.queue <- command{id: uint32(len(events) + 1 + i), at: now, value: value}:
			if value != 0 {
				display.start(i, now)
			}
			return true
		default:
			gameStatus = "Очередь SimConnect заполнена"
			return false
		}
	})
}

func pollGame() {
	if keyboardOnly || sim.queue == nil || controls.paused {
		return
	}
	layout, _, _ := getLayout.Call(0)
	fallback.scan(&controls, func(k key) bool {
		vk, _, _ := mapKey.Call(uintptr(k), 1, layout)
		if vk == 0 {
			return false
		}
		state, _, _ := keyState.Call(vk)
		return state&0x8000 != 0
	}, modified())
}

var mapKey = user.NewProc("MapVirtualKeyExW")
var getLayout = user.NewProc("GetKeyboardLayout")

func localPort() int {
	var h syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, wide(`Software\Microsoft\Microsoft Games\Flight Simulator`), 0, syscall.KEY_QUERY_VALUE, &h) != nil {
		return 0
	}
	defer syscall.RegCloseKey(h)
	var data [32]byte
	n, kind := uint32(len(data)), uint32(0)
	if syscall.RegQueryValueEx(h, wide("SimConnect_Port_IPv4"), nil, &kind, &data[0], &n) != nil {
		return 0
	}
	if kind == syscall.REG_DWORD && n == 4 {
		return int(binary.LittleEndian.Uint32(data[:]))
	}
	if kind == syscall.REG_SZ {
		var value []uint16
		for i := uint32(0); i+1 < n; i += 2 {
			value = append(value, binary.LittleEndian.Uint16(data[i:]))
		}
		port, _ := strconv.Atoi(syscall.UTF16ToString(value))
		return port
	}
	return 0
}
func dialSim() (transport, uint32, error) {
	const pipe = `\\.\pipe\Microsoft Flight Simulator\SimConnect`
	// SECURITY_SQOS_PRESENT | SECURITY_ANONYMOUS. The local pipe server
	// does not need to impersonate the user.
	h, err := syscall.CreateFile(wide(pipe), syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED|0x100000, 0)
	if err == nil {
		var pid uint32
		kernel.NewProc("GetNamedPipeServerProcessId").Call(uintptr(h), uintptr(unsafe.Pointer(&pid)))
		f := os.NewFile(uintptr(h), pipe)
		if f.SetDeadline(time.Now().Add(time.Second)) == nil {
			return f, pid, nil
		}
		f.Close()
		err = os.ErrDeadlineExceeded
	}
	if port := localPort(); port > 0 && port <= 65535 {
		c, e := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(port), time.Second)
		return c, 0, e
	}
	return nil, 0, err
}
func connectLoop() {
	for {
		conn, pid, err := dialSim()
		status := "SimConnect недоступен"
		if err == nil {
			err = runSession(conn, pid, updates)
			status = "Нет ответа SimConnect"
			if err != nil && strings.HasPrefix(err.Error(), "SimConnect #") {
				status = err.Error()
			}
		}
		updates <- link{status: status}
		time.Sleep(2500 * time.Millisecond)
	}
}
func direct(k key) bool {
	id := eventID(k)
	if id == 0 || keyboardOnly || !inGame || sim.queue == nil {
		return false
	}
	if id <= 6 {
		gameStatus = "SimConnect  •  " + axes[(id-1)/2].event
		return true
	}
	select {
	case sim.queue <- command{id: id, at: time.Now()}:
		gameStatus = "SimConnect  •  " + events[id-1].name
	default:
		gameStatus = "Очередь SimConnect заполнена"
	}
	return true
}
