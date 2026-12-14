package main

import (
	"archive/zip"
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Compiled-in release pins. Never execute downloaded files or use paths from a remote catalog.
type mod struct {
	Name, Folder, URL, SHA, Min string
	Bytes                       int64
}

var mods = []mod{
	{"Cessna 208B Grand Caravan EX · 2109.2", "C208B-mod", "https://github.com/SheepCreativeSoftware/msfs2020-C208-Improvment-Mod/releases/download/v2109.2/msfs2020-C208-Improvment-Mod.v2109.2.zip", "d1e9529e6d76b2686307c880478eb65af2a454e964a6eb1e713b77590ddf9605", "1.18.11", 23789764},
	{"Working Title Citation CJ4 · 0.12.7", "workingtitle-aircraft-cj4", "https://github.com/Working-Title-MSFS-Mods/fspackages/releases/download/cj4-v0.12.7/workingtitle-cj4-v0.12.7.zip", "85bf3d4cc7184a5fdd082e63ac82cfeee270413c2c67000a9cf944bb7ab8e5ca", "1.14.5", 47512863},
	{"Salty 747-8 · 0.4.0", "salty-747", "https://github.com/saltysimulations/salty-747/releases/download/v0.4.0/salty-747.zip", "99c70e9d0358592f3941a0b2b398db3c7939f7936bc03031eb76e2ddc8976a8e", "1.10.6", 2276345},
	{"JMB VL-3 Rotax 915 · 0.42", "community-vl3rotax915", "https://github.com/ronalove/fs2020-vl3-rotax915/releases/download/v0.42/community-vl3rotax915.zip", "54a87bfef62b6b2e2fd7a1ca0c9648d2789ac1d5325687a6f0c679ac1ae98555", "1.8.2", 245319157},
	{"FlyByWire A32NX · 0.7.0", "flybywire-aircraft-a320-neo", "https://github.com/flybywiresim/aircraft/releases/download/v0.7.0/A32NX-stable.zip", "39b3e0969f7b84a9ac82aa81b196b4dc65b26225b1ca23346bc7e125f996127a", "1.9.5", 1076582345},
	{"Daher TBM 930 Improvement · 0.6.1", "aircraft-tbm930-improvement", "https://github.com/mixMugz/msfs_tbm930_project/releases/download/v0.6.1/aircraft-tbm930-improvement-0.6.1.zip", "ac40dd1b7860f802ee3efe5c7afae40b3dab475fd157554523ccf701cb133752", "1.19.8", 8495365},
	{"Бухта Провидения UHMD · 0.1.1b", "egoroffse-uhmd", "https://github.com/egoroffse/provideniya-bay/releases/download/v0.1.1b/egoroffse-uhmd.v0.1.1beta.zip", "d5996371f9db63d35346e8f994d4a981a5fa7206db7f98d6afefdc537b16bbfa", "1.19.9", 1042308},
}

func patch(s string) (int, error) {
	if s == "" || s == "1.19" {
		return 0, nil
	}
	parts := strings.Split(s, ".")
	if (len(parts) == 3 || len(parts) == 4) && parts[0] == "1" && parts[1] == "19" {
		if len(parts) == 4 {
			if _, err := strconv.ParseUint(parts[3], 10, 16); err != nil {
				return 0, err
			}
		}
		n, err := strconv.ParseUint(parts[2], 10, 16)
		return int(n), err
	}
	return 0, fmt.Errorf("нужна версия 1.19.x")
}

func (m mod) allowed(build int) bool {
	if !strings.HasPrefix(m.Min, "1.19.") {
		return true
	}
	n, err := patch(m.Min)
	return err == nil && build >= n
}
func (m mod) verify(file *os.File) error {
	h := sha256.New()
	n, err := io.Copy(h, file)
	if err != nil {
		return err
	}
	if n != m.Bytes || fmt.Sprintf("%x", h.Sum(nil)) != m.SHA {
		return fmt.Errorf("размер или SHA-256 не совпадает")
	}
	return nil
}

func (m mod) extract(file *os.File, dir string) error {
	if err := m.verify(file); err != nil {
		return err
	}
	z, err := zip.NewReader(file, m.Bytes)
	if err != nil {
		return err
	}
	for _, f := range z.File {
		path := strings.ReplaceAll(f.Name, "\\", "/")
		// The Salty and UHMD releases also ship documentation at ZIP root.
		switch path {
		case "ReadMe.txt", "LICENSE", "CODE_OF_CONDUCT.md", "third_party_licenses":
			path = m.Folder + "/_notes/" + path
		}
		if !strings.HasPrefix(path, m.Folder+"/") || !filepath.IsLocal(filepath.FromSlash(path)) || strings.Contains(path, ":") ||
			strings.Contains("/"+path+"/", "/../") || f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("недопустимый путь %s", path)
		}
		if strings.HasSuffix(path, "/") {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		if err := copyEntry(f, dst); err != nil {
			return err
		}
	}
	root := filepath.Join(dir, m.Folder)
	var manifest struct {
		Minimum string `json:"minimum_game_version"`
	}
	var layout struct {
		Content []struct {
			Path string
			Size int64
		}
	}
	for name, dst := range map[string]any{"manifest.json": &manifest, "layout.json": &layout} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			return err
		}
		if err = json.Unmarshal(data, dst); err != nil {
			return err
		}
	}
	if manifest.Minimum != m.Min || len(layout.Content) == 0 {
		return fmt.Errorf("неверный манифест или layout")
	}
	for _, entry := range layout.Content {
		path := filepath.FromSlash(strings.ReplaceAll(entry.Path, "\\", "/"))
		if !filepath.IsLocal(path) {
			return fmt.Errorf("ошибка пути в layout")
		}
		info, err := os.Stat(filepath.Join(root, path))
		if err != nil || !info.Mode().IsRegular() || info.Size() != entry.Size {
			return fmt.Errorf("ошибка layout для %s", path)
		}
	}
	return nil
}
func copyEntry(f *zip.File, dst string) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}

type progress struct {
	done, total int64
	next        time.Time
}

func (p *progress) Write(data []byte) (int, error) {
	p.done += int64(len(data))
	if time.Now().After(p.next) {
		fmt.Printf("\r%.1f / %.1f МБ", float64(p.done)/1e6, float64(p.total)/1e6)
		p.next = time.Now().Add(time.Second)
	}
	return len(data), nil
}
func (m mod) prepare(base string) error {
	dst := filepath.Join(base, "Ready", m.Folder)
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		return fmt.Errorf("папка уже существует или недоступна, пропуск")
	}
	temp, err := os.MkdirTemp(base, ".m86-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	path := filepath.Join(base, filepath.Base(m.URL))
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		client := http.Client{Timeout: 90 * time.Minute}
		res, e := client.Get(m.URL)
		if e != nil {
			return e
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("GitHub вернул %s", res.Status)
		}
		file, err = os.Create(filepath.Join(temp, "download.zip"))
		if err != nil {
			return err
		}
		defer file.Close()
		if _, e = io.Copy(io.MultiWriter(file, &progress{total: m.Bytes}), io.LimitReader(res.Body, m.Bytes+1)); e != nil {
			return e
		}
		fmt.Println("\nПроверяю архив и распаковываю…")
		if _, e = file.Seek(0, 0); e != nil {
			return e
		}
	} else if err != nil {
		return err
	} else {
		defer file.Close()
	}
	if err = m.extract(file, temp); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	return os.Rename(filepath.Join(temp, m.Folder), dst)
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--catalog" {
		json.NewEncoder(os.Stdout).Encode(mods)
		return
	}
	in := bufio.NewScanner(os.Stdin)
	defer func() { fmt.Println("Enter — закрыть"); in.Scan() }()
	exe, err := os.Executable()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("M86 · Россия · MSFS 2020   /   Папка игры останется без изменений.")
	fmt.Println("Введи полную версию, например 1.19.9.0. Если знаешь только 1.19, нажми Enter.")
	if !in.Scan() {
		return
	}
	n, err := patch(strings.TrimSpace(in.Text()))
	if err != nil {
		fmt.Println("Ожидалась версия 1.19.x")
		return
	}
	for i, m := range mods {
		flag := ""
		if !m.allowed(n) {
			flag = " • пропуск по версии"
		}
		fmt.Printf("%d   %-42s   %6.1f МБ   от %s%s\n", i+1, m.Name, float64(m.Bytes)/1e6, m.Min, flag)
	}
	fmt.Println("Введи номера через пробел или 0 для всех доступных. Для всех оставь 6 ГБ свободного места.")
	if !in.Scan() {
		return
	}
	pick := map[int]bool{}
	for _, s := range strings.Fields(in.Text()) {
		i, e := strconv.Atoi(s)
		if e != nil || i < 0 || i > len(mods) {
			fmt.Println("Ошибка в номере")
			return
		}
		pick[i] = true
	}
	for i, m := range mods {
		if !(pick[0] || pick[i+1]) || !m.allowed(n) {
			continue
		}
		fmt.Println("Загрузка и проверка •", m.Name)
		if err := m.prepare(filepath.Dir(exe)); err != nil {
			fmt.Println("Ошибка •", err)
			continue
		}
		fmt.Println("Готово • Ready\\" + m.Folder)
	}
	fmt.Println("Скопируй нужные папки из Ready в Community по одной. Проверь каждую в игре.")
}
