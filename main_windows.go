//go:build windows && amd64

package main

import (
	"runtime"
	"strings"
	"syscall"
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
	controls                  = engine{send: send}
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

func isGame(w uintptr) bool {
	var pid uint32
	getPID.Call(w, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return false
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
func syncFocus() bool {
	w, _, _ := foreground.Call()
	if w != activeWindow {
		activeWindow = w
		controls.last = ""
		controls.target = 0
		controls.flush()
		inGame = w != 0 && w != hwnd && isGame(w)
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
			if controls.handle(k, up, !up && modified()) {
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
	case 0x0113:
		syncFocus()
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
		case y >= 110 && y < 152 && x >= 606 && x < 792:
			controls.toggle()
		case y >= 492 && y < 538 && x >= 45 && x < 225:
			controls.flush()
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
		controls.flush()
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
	hwnd, _, _ = user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(c.name)), uintptr(unsafe.Pointer(wide("M86 Flight   /   MSFS 2020"))), style, 0x80000000, 0x80000000, uintptr(r.right-r.left), uintptr(r.bottom-r.top), 0, 0, h, 0)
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
	user.NewProc("SetTimer").Call(hwnd, 1, 60, 0)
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
