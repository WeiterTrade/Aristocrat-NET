package main

// Автообновление (Windows и Linux; на Android — своё, в приложении).
//
// Новые версии лежат в релизах GitHub:
//   - для всех — публичный репозиторий программы (WeiterTrade/Aristocrat-NET);
//   - Edward Version и сборка разработчика — приватный репозиторий (WeiterTrade/Aristocrat-NET-Edward),
//     доступ по ключу только для чтения, который вшивается в эти сборки при сборке (-X main.updateToken=…).
//
// Программа раз в 12 часов проверяет последний релиз. Если версия новее — сообщает в интерфейсе.
// Ставится обновление только по нажатию: Windows (установленная программа) — скачивается установщик
// и запускается без вопросов (Windows спросит права администратора), программа закрывается и
// после установки запускается снова; Linux и переносная версия — файл скачивается в «Загрузки».

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	updateRepoPublic  = "WeiterTrade/Aristocrat-NET"
	updateRepoPrivate = "WeiterTrade/Aristocrat-NET-Edward"
)

// updateToken — ключ чтения приватного репозитория (только Edward Version и сборка разработчика).
var updateToken = ""

type updateInfo struct {
	Version string `json:"version"`         // новая версия ("" — обновлений нет)
	Asset   string `json:"asset,omitempty"` // имя файла
	Size    int64  `json:"size,omitempty"`
	Status  string `json:"status,omitempty"` // для интерфейса: «скачиваю 40%», ошибка…
	Busy    bool   `json:"busy,omitempty"`
	url     string // адрес файла (для приватного репозитория — адрес API)
	checked time.Time
}

var upd struct {
	sync.Mutex
	info updateInfo
}

func updatePrivate() bool { return edition == "edward" || devBuild }

func updateRepo() string {
	if updatePrivate() {
		return updateRepoPrivate
	}
	return updateRepoPublic
}

// versionNewer: a новее b («0.11.0.150» > «0.11.0.145»).
func versionNewer(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// installedWindows — программа поставлена установщиком (рядом есть программа удаления).
func installedWindows() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	m, _ := filepath.Glob(filepath.Join(filepath.Dir(exe), "unins*.exe"))
	return len(m) > 0
}

// updateAssetRe — какой файл релиза подходит этой программе.
func updateAssetRe(goos string, installed bool) *regexp.Regexp {
	kind := ""
	switch {
	case edition == "edward":
		kind = "Edward-"
	case devBuild:
		kind = "Dev-"
	}
	switch goos {
	case "windows":
		if installed || devBuild { // у сборки разработчика есть только установщик
			return regexp.MustCompile(`^AristocratNET-` + kind + `Setup-[0-9.]+\.exe$`)
		}
		return regexp.MustCompile(`^AristocratNET-` + kind + `Portable-[0-9.]+-windows\.zip$`)
	case "linux":
		if kind == "" {
			return regexp.MustCompile(`^obhod_[0-9.]+(-[0-9]+)?_amd64\.deb$`)
		}
		return regexp.MustCompile(`^AristocratNET-` + kind + `[0-9.]+-linux-amd64\.deb$`)
	}
	return nil
}

func updateClient() *http.Client {
	return &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil, DialContext: netDial}}
}

func updateRequest(ctx context.Context, url, accept string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "AristocratNET/"+appVersion)
	if updatePrivate() && updateToken != "" {
		req.Header.Set("Authorization", "Bearer "+updateToken)
	}
	return req, nil
}

type ghRelease struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
		URL  string `json:"url"`
		DL   string `json:"browser_download_url"`
	} `json:"assets"`
}

// pickUpdate — подходящий файл из релиза (ok=false — нет файла для этой системы).
func pickUpdate(rel ghRelease, goos string, installed, private bool) (updateInfo, bool) {
	re := updateAssetRe(goos, installed)
	if re == nil {
		return updateInfo{}, false
	}
	for _, as := range rel.Assets {
		if re.MatchString(as.Name) {
			u := as.DL
			if private {
				u = as.URL // приватный репозиторий: только через API с ключом
			}
			return updateInfo{Version: strings.TrimPrefix(rel.Tag, "v"), Asset: as.Name, Size: as.Size, url: u}, true
		}
	}
	return updateInfo{}, false
}

// checkUpdate спрашивает GitHub о последнем релизе.
func (a *App) checkUpdate(ctx context.Context) error {
	if !regexp.MustCompile(`^\d+(\.\d+)+$`).MatchString(appVersion) {
		return errors.New("версия собрана вручную — обновления не проверяются")
	}
	if updatePrivate() && updateToken == "" {
		return errors.New("в сборке нет ключа обновлений (секрет EDWARD_READ_TOKEN)")
	}
	req, err := updateRequest(ctx, "https://api.github.com/repos/"+updateRepo()+"/releases/latest", "application/vnd.github+json")
	if err != nil {
		return err
	}
	resp, err := updateClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	a.tokenExpiryWarn(resp.Header.Get("Github-Authentication-Token-Expiration"))
	switch resp.StatusCode {
	case 200:
	case 401, 403:
		return fmt.Errorf("GitHub не пустил (код %d) — ключ обновлений недействителен или истёк", resp.StatusCode)
	case 404:
		return errors.New("релизов пока нет")
	default:
		return fmt.Errorf("GitHub ответил кодом %d", resp.StatusCode)
	}
	var rel ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return err
	}
	upd.Lock()
	defer upd.Unlock()
	upd.info.checked = time.Now()
	if !versionNewer(rel.Tag, appVersion) {
		if !upd.info.Busy {
			upd.info = updateInfo{checked: upd.info.checked}
		}
		return nil
	}
	info, ok := pickUpdate(rel, runtime.GOOS, installedWindows(), updatePrivate())
	if !ok {
		return nil
	}
	if upd.info.Version != info.Version && !upd.info.Busy {
		a.logf("Доступно обновление %s", info.Version)
		info.checked = upd.info.checked
		upd.info = info
	}
	return nil
}

var tokenWarned time.Time

// tokenExpiryWarn — за месяц до окончания срока ключа обновлений — запись в журнал.
func (a *App) tokenExpiryWarn(h string) {
	if h == "" || time.Since(tokenWarned) < 24*time.Hour {
		return
	}
	t, err := time.Parse("2006-01-02 15:04:05 MST", h)
	if err != nil {
		return
	}
	if left := time.Until(t); left < 30*24*time.Hour {
		tokenWarned = time.Now()
		a.logf("Ключ обновлений истекает %s — замените секрет EDWARD_READ_TOKEN и выпустите новую сборку", t.Format("02.01.2006"))
	}
}

// updateLoop — проверка через минуту после запуска и затем раз в 12 часов.
func (a *App) updateLoop() {
	time.Sleep(time.Minute)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		if err := a.checkUpdate(ctx); err != nil {
			a.jr.add("Проверка обновлений: " + err.Error())
		}
		cancel()
		time.Sleep(12 * time.Hour)
	}
}

func updateState() updateInfo {
	upd.Lock()
	defer upd.Unlock()
	return upd.info
}

func setUpdateStatus(busy bool, s string) {
	upd.Lock()
	upd.info.Busy, upd.info.Status = busy, s
	upd.Unlock()
}

// downloadUpdate скачивает файл обновления в dir.
func downloadUpdate(dir string) (string, error) {
	info := updateState()
	if info.Version == "" || info.url == "" {
		return "", errors.New("обновлений нет")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	req, err := updateRequest(ctx, info.url, "application/octet-stream")
	if err != nil {
		return "", err
	}
	cl := updateClient()
	cl.Timeout = 0
	resp, err := cl.Do(req) // переадресация на хранилище GitHub — Go сам не передаёт туда ключ
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("GitHub ответил кодом %d", resp.StatusCode)
	}
	_ = os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, info.Asset)
	tmp := p + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	var got int64
	buf := make([]byte, 64<<10)
	last := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return "", werr
			}
			got += int64(n)
			if info.Size > 0 && time.Since(last) > 300*time.Millisecond {
				last = time.Now()
				setUpdateStatus(true, fmt.Sprintf("Скачиваю обновление: %d%%", got*100/info.Size))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return "", rerr
		}
	}
	f.Close()
	if info.Size > 0 && got != info.Size {
		return "", errors.New("файл скачался не полностью")
	}
	_ = os.Remove(p)
	if err := os.Rename(tmp, p); err != nil {
		return "", err
	}
	return p, nil
}

func downloadsDir() string {
	home, _ := os.UserHomeDir()
	for _, d := range []string{"Downloads", "Загрузки"} {
		if st, err := os.Stat(filepath.Join(home, d)); err == nil && st.IsDir() {
			return filepath.Join(home, d)
		}
	}
	return home
}

// installUpdate: quit=true — установщик запущен, программу нужно закрыть; иначе msg — что сделать.
func (a *App) installUpdate() (quit bool, msg string, err error) {
	upd.Lock()
	if upd.info.Busy {
		upd.Unlock()
		return false, "", errors.New("обновление уже скачивается")
	}
	upd.info.Busy = true
	upd.Unlock()
	defer func() {
		st := ""
		if err != nil {
			st = "Не удалось обновить: " + err.Error()
		}
		setUpdateStatus(quit, st)
	}()
	setUpdateStatus(true, "Скачиваю обновление…")
	info := updateState()
	if runtime.GOOS == "windows" && strings.HasSuffix(info.Asset, ".exe") {
		p, err := downloadUpdate(filepath.Join(os.TempDir(), "AristocratNET-update"))
		if err != nil {
			return false, "", err
		}
		a.logf("Обновление %s скачано — запускаю установку", info.Version)
		if err := runInstaller(p); err != nil {
			return false, "", err
		}
		return true, "", nil
	}
	dir := downloadsDir()
	p, err := downloadUpdate(dir)
	if err != nil {
		return false, "", err
	}
	openLink(dir)
	if runtime.GOOS == "linux" {
		msg = "Обновление скачано в «" + filepath.Base(dir) + "»: " + filepath.Base(p) + ". Закройте программу и откройте файл двойным щелчком — он установится поверх старой версии."
	} else {
		msg = "Обновление скачано в «" + filepath.Base(dir) + "»: " + filepath.Base(p) + ". Закройте программу и распакуйте архив поверх старой папки."
	}
	a.logf("Обновление %s скачано: %s", info.Version, p)
	return false, msg, nil
}
