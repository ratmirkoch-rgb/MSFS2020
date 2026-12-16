//go:build windows && amd64

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

func dialog(text string, flags uintptr) bool {
	p, _ := syscall.UTF16PtrFromString(text)
	title, _ := syscall.UTF16PtrFromString("M86 • Профиль MSFS 2020")
	code, _, _ := syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(title)), flags)
	return code == 6
}
func checkStopped() error {
	snapshot, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(snapshot)
	var p syscall.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for err = syscall.Process32First(snapshot, &p); err == nil; err = syscall.Process32Next(snapshot, &p) {
		name := syscall.UTF16ToString(p.ExeFile[:])
		if strings.EqualFold(name, "FlightSimulator.exe") || strings.EqualFold(name, "M86-Flight.exe") {
			return errors.New("Закрой игру и M86 Flight перед установкой или откатом.")
		}
	}
	if err != syscall.ERROR_NO_MORE_FILES {
		return err
	}
	return nil
}
func locate() (string, error) {
	if len(os.Args) > 1 {
		if len(os.Args) != 2 {
			return "", errors.New("Перетащи один файл профиля или одну папку.")
		}
		s, err := os.Stat(os.Args[1])
		if err != nil {
			return "", err
		}
		if !s.IsDir() {
			return filepath.Abs(os.Args[1])
		}
	}
	var dirs []string
	if len(os.Args) == 2 {
		dirs = []string{os.Args[1]}
	} else {
		exe, _ := os.Executable()
		dirs = []string{filepath.Dir(exe)}
		for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
			if root := os.Getenv(env); root != "" {
				dirs = append(dirs, filepath.Join(root, "Steam", "userdata", "*", "1250410", "remote"))
			}
		}
		for _, env := range []string{"APPDATA", "LOCALAPPDATA", "PUBLIC", "ProgramData", "USERPROFILE"} {
			root := os.Getenv(env)
			if root == "" {
				continue
			}
			if env == "PUBLIC" || env == "USERPROFILE" {
				root = filepath.Join(root, "Documents")
			}
			for _, sub := range []string{"1250410", `*\1250410`, `*\*\1250410`, `Steam\*\1250410`, "Microsoft Flight Simulator"} {
				folder := filepath.Join(root, sub)
				dirs = append(dirs, folder, filepath.Join(folder, "remote"), filepath.Join(folder, "Saves"), filepath.Join(folder, "Saves", "remote"))
			}
		}
	}
	found := map[string]string{}
	for _, dir := range dirs {
		paths, _ := filepath.Glob(filepath.Join(dir, "inputprofile_*"))
		for _, path := range paths {
			full, err := filepath.Abs(path)
			if err != nil {
				continue
			}
			if _, ok := found[strings.ToLower(full)]; ok {
				continue
			}
			src, err := readProfile(full)
			if err != nil || !bytes.Contains(bytes.ToUpper(src), []byte("M86")) {
				continue
			}
			if _, _, err = patch(src); err == nil {
				found[strings.ToLower(full)] = full
			}
		}
	}
	if len(found) == 1 {
		for _, f := range found {
			return f, nil
		}
	}
	if len(found) > 1 {
		return "", errors.New("Найдено несколько профилей M86. Перетащи нужный inputprofile_… на M86-Setup.exe. Ничего не изменено.")
	}
	return "", errors.New("Не найден поддерживаемый профиль M86.\n\nСоздай копию стандартной клавиатуры с именем M86, сохрани и закрой игру. Если папка нестандартная, перетащи на M86-Setup.exe папку с файлами inputprofile_… или один файл.\n\nХранилища WGS и двоичные файлы не поддерживаются. Ничего не изменено.")
}

func run() error {
	if err := checkStopped(); err != nil {
		return err
	}
	path, err := locate()
	if err != nil {
		return err
	}
	before, err := readProfile(path)
	if err != nil {
		return err
	}
	after, n, err := patch(before)
	if err != nil {
		return err
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	id := digest([]byte(strings.ToLower(path)))
	backup := filepath.Join(root, "M86-Profile", "Backup", id[:16])
	prompt := fmt.Sprintf("Восстановить недостающие команды M86 и применить раскладку? Изменённых блоков — %d.\nШасси — G, Alt+G и Ctrl+G. Закрылки — F5–F8.\nСуществующие назначения этих команд и других клавиш раскладки M86 будут обновлены.", n)
	result := "Профиль M86 записан. Открой MSFS 2020 и проверь в профиле M86 строку «ШАССИ ПЕРЕКЛ» — G. Для отмены закрой игру и запусти установщик снова."
	if n == 0 {
		after = findUndo(backup, before)
		if after == nil {
			return errors.New("Назначения уже совпадают с M86. Подходящая резервная копия не найдена. Ничего не изменено.")
		}
		prompt = "Раскладка M86 уже установлена. Вернуть исходное содержимое профиля из резервной копии?"
		result = "Предыдущее содержимое профиля восстановлено."
	}
	verify, _, err := patch(after)
	if err != nil || (n != 0 && !bytes.Equal(verify, after)) || (n == 0 && !bytes.Equal(verify, before)) {
		return unsupported
	}
	if !dialog(prompt+"\n\n"+path+"\n\nПапка резервных копий:\n"+backup, 0x124) {
		return nil
	}
	if err = checkStopped(); err != nil {
		return err
	}
	if err = commit(path, backup, before, after); err != nil {
		return err
	}
	dialog(result+"\n\n"+backup, 0x40)
	return nil
}
func main() {
	if err := run(); err != nil {
		dialog(err.Error(), 0x30)
	}
}
