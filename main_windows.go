//go:build windows && amd64

package main

import (
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	user                      = syscall.NewLazyDLL("user32.dll")
	kernel                    = syscall.NewLazyDLL("kernel32.dll")
	gdi                       = syscall.NewLazyDLL("gdi32.dll")
	foreground                = user.NewProc("GetForegroundWindow")
	getPID                    = user.NewProc("GetWindowThreadProcessId")
	keyState                  = user.NewProc("GetAsyncKeyState")
	sendInput                 = user.NewProc("SendInput")
	nextHook                  = user.NewProc("CallNextHookEx")
	invalidate                = user.NewProc("InvalidateRect")
	hwnd, hook, activeWindow  uintptr
	testMode, showPad, inGame bool
	received                  string
	controls                  = engine{send: send, route: direct}
)

func wide(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }
func alert(s string) {
	user.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(wide(s))), uintptr(unsafe.Pointer(wide("M86 Flight"))), 0x30)
}
func redraw() { invalidate.Call(hwnd, 0, 0) }

type input struct {
	kind, pad            uint32
	vk, scan             uint16
	flags, time, padding uint32
	extra, tail          uintptr
}

func send(k key, up bool) bool {
	i := input{kind: 1, scan: uint16(k & 255), flags: 8}
	if k&256 != 0 || k == lock {
		i.flags |= 1
	}
	if up {
		i.flags |= 2
	}
	n, _, _ := sendInput.Call(1, uintptr(unsafe.Pointer(&i)), unsafe.Sizeof(i))
	return n == 1
}

var boundWindow uintptr
var boundPID uint32
var bindHotkey bool

func processID(w uintptr) uint32 {
	var pid uint32
	getPID.Call(w, uintptr(unsafe.Pointer(&pid)))
	return pid
}
func bindCurrent() {
	w, _, _ := foreground.Call()
	if w == 0 || w == hwnd {
		return
	}
	pid := processID(w)
	if w == boundWindow && pid == boundPID {
		boundWindow, boundPID = 0, 0
		gameStatus = "Привязка окна снята"
	} else if pid != 0 {
		boundWindow, boundPID = w, pid
		gameStatus = "Окно привязано вручную"
	}
	activeWindow = 0
	syncFocus()
}
func isGame(w uintptr) bool {
	pid := processID(w)
	if pid == 0 {
		return false
	}
	if (w == boundWindow && pid == boundPID) || pid == sim.pid {
		return true
	}
	h, _, _ := kernel.NewProc("OpenProcess").Call(0x1000, 0, uintptr(pid))
	if h == 0 {
		return false
	}
	defer kernel.NewProc("CloseHandle").Call(h)
	var buf [2048]uint16
	size := uint32(len(buf))
	ok, _, _ := kernel.NewProc("QueryFullProcessImageNameW").Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return false
	}
	name := syscall.UTF16ToString(buf[:size])
	return strings.EqualFold(name[strings.LastIndexByte(name, '\\')+1:], "FlightSimulator.exe")
}
func clearInput() {
	controls.flush()
	clear(fallback)
	drive(time.Now())
}
func syncFocus() bool {
	w, _, _ := foreground.Call()
	if w != activeWindow {
		activeWindow = w
		controls.last = ""
		controls.target = 0
		clearInput()
		inGame = w != 0 && w != hwnd && isGame(w)
		if inGame {
			testMode = false
		}
		if inGame && !started {
			started = true
			sim.status = "Подключение к SimConnect…"
			go connectLoop()
		}
		redraw()
	}
	return inGame || (testMode && w == hwnd)
}
func modified() bool {
	for _, vk := range [...]uintptr{16, 17, 18, 91, 92} {
		state, _, _ := keyState.Call(vk)
		if state&0x8000 != 0 {
			return true
		}
	}
	return false
}

type event struct {
	VK, Scan, Flags, Time uint32
	Extra                 uintptr
}

// Windows owns lParam only for the duration of the hook.
func keyboard(code int, msg uintptr, ev *event) uintptr {
	if code == 0 {
		if ev.Flags&0x10 == 0 && syncFocus() {
			k := key(ev.Scan)
			if ev.Flags&1 != 0 {
				k |= 256
			}
			up := ev.Flags&0x80 != 0
			paused, fault := controls.paused, controls.fault
			if !fallback[k] && controls.handle(k, up, !up && modified()) {
				if inGame {
					drive(time.Now())
				}
				if inGame && !up && controls.down[k] != 0 {
					gameStatus = "Клавиатура  •  " + controls.last
				}
				if testMode && activeWindow == hwnd && !up && controls.down[k] != 0 {
					received = "…"
				}
				if !inGame || paused != controls.paused || fault != controls.fault {
					redraw()
				}
				return 1
			}
		}
	}
	result, _, _ := nextHook.Call(hook, uintptr(code), msg, uintptr(unsafe.Pointer(ev)))
	return result
}

type windowClass struct {
	size, style                        uint32
	procedure                          uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	smallIcon                          uintptr
}
type rect struct{ left, top, right, bottom int32 }
type message struct {
	w       uintptr
	id      uint32
	wp, lp  uintptr
	time    uint32
	x, y    int32
	private uint32
}

func windowProc(w, msg, wp, lp uintptr) uintptr {
	switch msg {
	case 0x000f:
		paint(w)
	case 0x0014:
		return 1
	case 0x0312:
		if wp == 1 {
			bindCurrent()
		}
		return 0
	case 0x0113:
		select {
		case update := <-updates:
			if sim.queue != update.queue || sim.pid != update.pid {
				display = feedback{}
				driver = axisDriver{}
				gameStatus = ""
				clearInput()
				activeWindow = 0
			}
			if sim.status != update.status {
				redraw()
			}
			if update.queue != nil {
				controls.fault = false
			}
			sim = update
		default:
		}
		if boundWindow != 0 && processID(boundWindow) != boundPID {
			boundWindow, boundPID = 0, 0
			activeWindow = 0
		}
		for len(sim.samples) > 0 {
			s := <-sim.samples
			prev := display
			display.read(s)
			if prev.peak != display.peak || prev.latest.autopilot != s.autopilot || prev.latest.at.IsZero() || display.count == 2 {
				redraw()
			}
		}
		if syncFocus() && inGame {
			pollGame()
			now := time.Now()
			controls.repeat(now)
			drive(now)
		}
		return 0
	case 0x0100, 0x0104:
		if testMode {
			scan := key((lp >> 16) & 511)
			if scan == lock|256 {
				scan = lock
			}
			for _, table := range [][]binding{pad, flight} {
				for _, b := range table {
					if b.dst == scan && scan == controls.target {
						received = b.to
						redraw()
						return 0
					}
				}
			}
		}
		if msg == 0x0104 {
			break
		}
		return 0
	case 0x0201:
		x, y := int(lp&65535), int(lp>>16&65535)
		switch {
		case y >= 110 && y < 152 && x >= 28 && x < 352:
			showPad = x >= 186
		case y >= 110 && y < 152 && x >= 372 && x < 588:
			clearInput()
			keyboardOnly = !keyboardOnly
			gameStatus = ""
		case y >= 110 && y < 152 && x >= 606 && x < 792:
			clearInput()
			controls.toggle()
		case y >= 492 && y < 538 && x >= 45 && x < 225:
			clearInput()
			testMode = !testMode
			controls.last = ""
			controls.target = 0
			received = ""
			controls.fault = false
		default:
			return 0
		}
		redraw()
		return 0
	case 2:
		clearInput()
		user.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	r, _, _ := user.NewProc("DefWindowProcW").Call(w, msg, wp, lp)
	return r
}
func main() {
	runtime.LockOSThread()
	mutex, _, err := kernel.NewProc("CreateMutexW").Call(0, 0, uintptr(unsafe.Pointer(wide("Local\\M86Flight2020"))))
	if mutex == 0 || err == syscall.Errno(183) {
		alert("Не удалось запустить M86 Flight. Проверьте, не открыто ли уже окно приложения.")
		return
	}
	defer kernel.NewProc("CloseHandle").Call(mutex)
	h, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	cursor, _, _ := user.NewProc("LoadCursorW").Call(0, 32512)
	icon, _, _ := user.NewProc("LoadIconW").Call(0, 32512)
	c := windowClass{instance: h, procedure: syscall.NewCallback(windowProc), cursor: cursor, icon: icon, name: wide("M86Window")}
	c.size = uint32(unsafe.Sizeof(c))
	n, _, _ := user.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&c)))
	if n == 0 {
		alert("Ошибка регистрации окна")
		return
	}
	const style = 0xca0000
	r := rect{0, 0, width, height}
	user.NewProc("AdjustWindowRect").Call(uintptr(unsafe.Pointer(&r)), style, 0)
	hwnd, _, _ = user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(c.name)), uintptr(unsafe.Pointer(wide("M86 Flight 2.1   /   MSFS 2020"))), style, 0x80000000, 0x80000000, uintptr(r.right-r.left), uintptr(r.bottom-r.top), 0, 0, h, 0)
	if hwnd == 0 {
		alert("Не удалось создать окно")
		return
	}
	hook, _, _ = user.NewProc("SetWindowsHookExW").Call(13, syscall.NewCallback(keyboard), h, 0)
	if hook == 0 {
		alert("Windows не разрешила обработку клавиатуры.")
		return
	}
	defer user.NewProc("UnhookWindowsHookEx").Call(hook)
	hot, _, _ := user.NewProc("RegisterHotKey").Call(hwnd, 1, 0x4006, 0x7a)
	bindHotkey = hot != 0
	if bindHotkey {
		defer user.NewProc("UnregisterHotKey").Call(hwnd, 1)
	}
	user.NewProc("SetTimer").Call(hwnd, 1, 20, 0)
	user.NewProc("ShowWindow").Call(hwnd, 1)
	get := user.NewProc("GetMessageW")
	dispatch := user.NewProc("DispatchMessageW")
	var m message
	for {
		ok, _, _ := get.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ok) <= 0 {
			break
		}
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
}
