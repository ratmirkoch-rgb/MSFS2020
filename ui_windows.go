//go:build windows && amd64

package main

import "unsafe"

const (
	width  = 820
	height = 644
	base   = 0x0b1423
	panel  = 0x142236
	white  = 0xf1f6ff
	muted  = 0xa6bbd3
	mint   = 0x66ebca
	blue   = 0x233952
	amber  = 0xffc976
)

var (
	selectObj = gdi.NewProc("SelectObject")
	deleteObj = gdi.NewProc("DeleteObject")
	textColor = gdi.NewProc("SetTextColor")
	textOut   = user.NewProc("DrawTextW")
	fillRect  = user.NewProc("FillRect")
	brush     = gdi.NewProc("CreateSolidBrush")
)

func rgb(c int) uintptr { return uintptr((c&255)<<16 | c&65280 | c>>16) }

type canvas uintptr

func (d canvas) box(x, y, w, h, c int) {
	r := rect{int32(x), int32(y), int32(x + w), int32(y + h)}
	b, _, _ := brush.Call(rgb(c))
	fillRect.Call(uintptr(d), uintptr(unsafe.Pointer(&r)), b)
	deleteObj.Call(b)
}

var fonts = map[int]uintptr{}

func (d canvas) text(x, y, w, h, size, c int, s string, center bool) {
	f := fonts[size]
	if f == 0 {
		weight := 400
		if size >= 17 {
			weight = 600
		}
		f, _, _ = gdi.NewProc("CreateFontW").Call(uintptr(-size), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(wide("Segoe UI"))))
		fonts[size] = f
	}
	prev, _, _ := selectObj.Call(uintptr(d), f)
	textColor.Call(uintptr(d), rgb(c))
	r := rect{int32(x), int32(y), int32(x + w), int32(y + h)}
	flags := uintptr(0x824)
	if center {
		flags++
	}
	textOut.Call(uintptr(d), uintptr(unsafe.Pointer(wide(s))), ^uintptr(0), uintptr(unsafe.Pointer(&r)), flags)
	selectObj.Call(uintptr(d), prev)
}
func (d canvas) button(x, y, w, h int, s string, on bool) {
	bg, fg := blue, white
	if on {
		bg, fg = mint, base
	}
	d.box(x, y, w, h, bg)
	d.text(x, y, w, h, 17, fg, s, true)
}
func (d canvas) draw() {
	d.box(0, 0, width, height, base)
	d.box(28, 26, 5, 51, mint)
	d.text(48, 18, 455, 40, 30, white, "M86  /  FLIGHT", false)
	d.text(49, 56, 500, 24, 15, muted, "ATTACK SHARK    •    Microsoft Flight Simulator 2020", false)
	status, color := "Ожидание окна игры", muted
	switch {
	case controls.fault:
		status, color = "Ошибка ввода", amber
	case controls.paused:
		status, color = "Переназначение выключено", amber
	case keyboardOnly && started:
		status, color = "Режим клавиатуры", muted
	case sim.queue != nil:
		status, color = sim.status, mint
	case started:
		status, color = sim.status, amber
	case testMode && activeWindow == hwnd:
		status, color = "Проверка клавиш", mint
	}
	d.box(502, 30, 290, 42, panel)
	d.box(517, 47, 8, 8, color)
	d.text(538, 30, 250, 42, 16, color, status, false)
	d.box(28, 94, 764, 1, blue)
	d.button(28, 110, 158, 42, "Полёт", !showPad)
	d.button(186, 110, 166, 42, "NumPad", showPad)
	mode := "Режим: авто"
	if keyboardOnly {
		mode = "Только клавиши"
	}
	d.button(372, 110, 216, 42, mode, false)
	toggle := "Выключить"
	if controls.paused {
		toggle = "Включить"
	}
	d.button(606, 110, 186, 42, toggle, controls.paused)
	if showPad {
		d.text(28, 164, 760, 32, 16, muted, "Удерживайте Ё (слева от 1) и нажмите указанную клавишу. Цифры — из верхнего ряда.", false)
		for i, b := range pad {
			x, y := 28+(i/6)*257, 205+(i%6)*44
			d.box(x, y, 249, 40, panel)
			d.button(x+6, y+4, 74, 32, b.from, controls.used(b.dst))
			d.text(x+98, y, 145, 40, 17, white, b.to, false)
		}
		d.text(542, 425, 249, 40, 15, muted, "Можно добавить Ctrl или Alt", true)
	} else {
		caption := "Клавиатура   /   Прямое управление включится при подключении к SimConnect."
		connected := sim.queue != nil && !keyboardOnly && !testMode
		if connected {
			caption = "SimConnect   /   Команды полёта идут напрямую. Сочетания с Ё работают через клавиатуру."
		}
		if keyboardOnly || testMode {
			caption = "Клавиатура   /   Стандартный профиль MSFS 2020"
		}
		if connected && display.latest.autopilot {
			caption = "MSFS сообщает, что включён автопилот. Для проверки ручного управления отключите его."
		}
		d.text(28, 164, 760, 32, 16, muted, caption, false)
		for i, b := range flight {
			x, y := 28+i%2*386, 205+i/2*44
			d.box(x, y, 378, 40, panel)
			d.button(x+6, y+4, 74, 32, b.from, controls.used(b.dst) || !controls.active[b.src].IsZero())
			if connected {
				b.to = "Напрямую"
			}
			d.text(x+96, y, 174, 40, 17, white, b.label, false)
			d.text(x+273, y, 101, 40, 15, muted, b.to, true)
		}
	}
	d.box(28, 480, 764, 70, panel)
	label, hint := "Проверить", "Включите проверку, чтобы испытать клавиши в этом окне."
	if started {
		hint = "Окно игры найдено. Нажмите W в кабине и вернитесь сюда."
	}
	if gameStatus != "" {
		hint = gameStatus
	}
	if testMode {
		label, hint = "Завершить", "Нажмите W или Ё + 8. Здесь появится результат."
		if controls.last != "" {
			hint = controls.last + "       Получено окном: " + received
		}
	}
	if controls.paused {
		hint = "Включите переназначение кнопкой сверху."
	}
	if controls.fault {
		hint = "Ввод заблокирован. Проверьте права запуска игры."
	}
	d.button(45, 492, 180, 46, label, testMode)
	if !testMode && sim.queue != nil && !keyboardOnly && !controls.paused {
		d.text(244, 484, 540, 31, 16, white, hint, false)
		d.text(244, 514, 540, 31, 16, mint, display.label(), false)
	} else {
		d.text(244, 481, 540, 68, 16, white, hint, false)
	}
	info := "Игра не найдена? В окне игры нажмите Ctrl + Shift + F11, чтобы привязать его."
	if boundWindow != 0 {
		info = "Окно привязано вручную. Для отмены в том же окне нажмите Ctrl + Shift + F11."
	}
	if !bindHotkey {
		info = "Ctrl + Shift + F11 недоступно. Закройте приложение, занявшее сочетание, и перезапустите."
	}
	d.text(28, 557, 770, 32, 16, mint, info, false)
	d.text(28, 594, 770, 32, 15, muted, "Ё + пробел — вкл. / выкл.    •    «Проверить» тестирует только клавиатуру в этом окне.", false)
}
func paint(w uintptr) {
	var ps [10]uint64
	dc, _, _ := user.NewProc("BeginPaint").Call(w, uintptr(unsafe.Pointer(&ps)))
	mem, _, _ := gdi.NewProc("CreateCompatibleDC").Call(dc)
	bmp, _, _ := gdi.NewProc("CreateCompatibleBitmap").Call(dc, width, height)
	old, _, _ := selectObj.Call(mem, bmp)
	gdi.NewProc("SetBkMode").Call(mem, 1)
	canvas(mem).draw()
	gdi.NewProc("BitBlt").Call(dc, 0, 0, width, height, mem, 0, 0, 0xcc0020)
	selectObj.Call(mem, old)
	deleteObj.Call(bmp)
	gdi.NewProc("DeleteDC").Call(mem)
	user.NewProc("EndPaint").Call(w, uintptr(unsafe.Pointer(&ps)))
}
