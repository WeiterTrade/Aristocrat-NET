package main

// Передача файлов в Privat Version (см. filebox.go — почтовый ящик на сервере): отправка из
// приложения, а входящие раз в 20 секунд забираются и сразу сохраняются в «Загрузки».
// Android: ядро кладёт файл в свою папку (-inbox) и сообщает приложению строкой «@file…»,
// приложение переносит его в «Загрузки» и показывает уведомление.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
)

type FilePeer struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Place  string    `json:"place,omitempty"`
	Online bool      `json:"online"`
	last   time.Time // для сортировки
}

type FileItem struct {
	ID   string    `json:"id"`
	From string    `json:"from"`
	Name string    `json:"name"`
	Size int64     `json:"size"`
	Time time.Time `json:"time"`
}

// fileBox — почтовый ящик: на сервере — свой (localBox), у остальных — через соединение с сервером.
type fileBox interface {
	Peers() ([]FilePeer, error)
	Inbox() ([]FileItem, error)
	Send(to, name string, r io.Reader, size int64) error
	Get(id string, w io.Writer) error
	Done(id string) error
}

// cleanFileName — безопасное имя файла (без папок и запрещённых в Windows символов).
func cleanFileName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if r := []rune(name); len(r) > 150 {
		ext := filepath.Ext(name)
		if len([]rune(ext)) > 20 {
			ext = ""
		}
		name = string(r[:150-len([]rune(ext))]) + ext
	}
	if name == "" {
		name = "файл"
	}
	return name
}

// ---------------------------------------------------------------------------
// Ящик на сервере, через соединение с ним (как у «Ебаной Чукотки», но без запаса соединений).

type remoteBox struct{ l *DevLink }

func (b remoteBox) client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{
		DisableKeepAlives: true,
		Proxy:             nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return b.l.socks(ctx, filesHost, 80, false)
		},
	}}
}

// netErr — без «Get "http://files.aristonet/…":» в начале.
func netErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func boxErr(resp *http.Response) error {
	if resp.StatusCode == 200 {
		return nil
	}
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
	if len(msg) == 0 || resp.StatusCode == 404 && strings.Contains(string(msg), "нет такого запроса") {
		return errors.New("на сервере старая версия — обновите программу на сервере")
	}
	return errors.New(string(msg))
}

func (b remoteBox) getJSON(path string, v any) error {
	resp, err := b.client(40 * time.Second).Get("http://" + filesHost + path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := boxErr(resp); err != nil {
		return err
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(v)
}

func (b remoteBox) Peers() ([]FilePeer, error) {
	var p []FilePeer
	return p, b.getJSON("/peers", &p)
}

func (b remoteBox) Inbox() ([]FileItem, error) {
	var p []FileItem
	return p, b.getJSON("/inbox", &p)
}

func (b remoteBox) Send(to, name string, r io.Reader, size int64) error {
	u := "http://" + filesHost + "/send?to=" + url.QueryEscape(to) + "&name=" + url.QueryEscape(name)
	req, err := http.NewRequest(http.MethodPost, u, io.NopCloser(r))
	if err != nil {
		return err
	}
	req.ContentLength = size
	resp, err := b.client(0).Do(req)
	if err != nil {
		return netErr(err)
	}
	defer resp.Body.Close()
	return boxErr(resp)
}

func (b remoteBox) Get(id string, w io.Writer) error {
	resp, err := b.client(0).Get("http://" + filesHost + "/get?id=" + url.QueryEscape(id))
	if err != nil {
		return netErr(err)
	}
	defer resp.Body.Close()
	if err := boxErr(resp); err != nil {
		return err
	}
	n, err := io.Copy(w, resp.Body)
	if err == nil && resp.ContentLength >= 0 && n != resp.ContentLength {
		err = errors.New("передача прервалась")
	}
	return err
}

func (b remoteBox) Done(id string) error {
	resp, err := b.client(40*time.Second).Post("http://"+filesHost+"/done?id="+url.QueryEscape(id), "text/plain", nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// ---------------------------------------------------------------------------
// Приложение: отправка и приём.

type FileRecv struct {
	Name string    `json:"name"`
	From string    `json:"from"`
	Path string    `json:"path"`
	Size int64     `json:"size"`
	Time time.Time `json:"time"`
}

type filesState struct {
	mu       sync.Mutex
	recv     []FileRecv // последние полученные (новые — в конце)
	recvSeq  int        // номер последнего полученного (интерфейс показывает новые)
	sending  string     // имя файла, который сейчас отправляется
	sent     int64
	total    int64
	sendErr  string
	sendOK   string
	inboxDir string           // Android: папка ядра (дальше файлом занимается приложение)
	onRecv   func(r FileRecv) // окно Windows: всплывающее сообщение
	failed   map[string]int   // неудачные попытки получить файл
	busy     map[string]bool  // файлы, которые сейчас скачиваются
	peers    []FilePeer       // последний список получателей
}

// filesAvailable — в сборке есть передача файлов (Privat Version и сборка разработчика).
func filesAvailable() bool { return directAvailable() }

func (a *App) fileBox() fileBox {
	if b := a.dev.localBox(); b != nil {
		return b
	}
	if a.eng.Direct != nil {
		return remoteBox{a.eng.Direct}
	}
	return nil
}

// filesLoop — раз в 20 секунд забирает входящие файлы.
func (a *App) filesLoop() {
	if !filesAvailable() {
		return
	}
	time.Sleep(8 * time.Second)
	for {
		if b := a.fileBox(); b != nil {
			if items, err := b.Inbox(); err == nil {
				for _, it := range items {
					a.receiveFile(b, it)
				}
			}
		}
		time.Sleep(20 * time.Second)
	}
}

// uniquePath — имя, которого ещё нет в папке («фото (2).jpg»).
func uniquePath(dir, name string) string {
	p := filepath.Join(dir, name)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 2; ; i++ {
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
	}
}

func (a *App) receiveFile(b fileBox, it FileItem) {
	f := &a.files
	f.mu.Lock()
	if f.busy == nil {
		f.busy, f.failed = map[string]bool{}, map[string]int{}
	}
	if f.busy[it.ID] || f.failed[it.ID] >= 5 {
		f.mu.Unlock()
		return
	}
	f.busy[it.ID] = true
	dir := f.inboxDir
	f.mu.Unlock()
	defer func() { f.mu.Lock(); delete(f.busy, it.ID); f.mu.Unlock() }()
	if dir == "" {
		dir = downloadsDir()
	}
	_ = os.MkdirAll(dir, 0o755)
	name := cleanFileName(it.Name)
	tmp, err := os.CreateTemp(dir, ".aristocrat-*.part")
	if err == nil {
		err = b.Get(it.ID, tmp)
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
	}
	var path string
	if err == nil {
		path = uniquePath(dir, name)
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		if tmp != nil {
			_ = os.Remove(tmp.Name())
		}
		f.mu.Lock()
		f.failed[it.ID]++
		n := f.failed[it.ID]
		f.mu.Unlock()
		a.logf("Файл «%s» от %s не получен (попытка %d): %s", name, it.From, n, shortErr(err))
		return
	}
	_ = b.Done(it.ID)
	r := FileRecv{Name: filepath.Base(path), From: it.From, Path: path, Size: it.Size, Time: time.Now()}
	f.mu.Lock()
	f.recv = append(f.recv, r)
	if len(f.recv) > 20 {
		f.recv = f.recv[len(f.recv)-20:]
	}
	f.recvSeq++
	cb := f.onRecv
	android := f.inboxDir != ""
	f.mu.Unlock()
	a.logf("Получен файл от %s: «%s» (%s)", it.From, r.Name, humanSize(it.Size))
	if android {
		a.machineLine("@file\t" + path + "\t" + r.Name + "\t" + it.From)
	}
	if cb != nil {
		cb(r)
	}
	if !android && runtime.GOOS == "linux" { // Linux: уведомление на рабочем столе
		if p, err := exec.LookPath("notify-send"); err == nil {
			go func() {
				_ = exec.Command(p, "-a", "Aristocrat NET", "-i", "folder-download", "Получен файл от "+it.From, r.Name+" — в папке «Загрузки»").Run()
			}()
		}
	}
}

// machineLine — служебная строка для приложения Android (печатается вместе с журналом).
func (a *App) machineLine(s string) {
	a.files.mu.Lock()
	android := a.files.inboxDir != ""
	a.files.mu.Unlock()
	if !android {
		return
	}
	a.mu.Lock()
	a.logs = append(a.logs, s)
	a.mu.Unlock()
}

// sendFile отправляет файл с диска получателю (в фоне; ход — в filesState).
func (a *App) sendFile(to, path string) error {
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	st, err := fh.Stat()
	if err != nil || st.IsDir() {
		fh.Close()
		return errors.New("это не файл")
	}
	start, err := a.sendBegin(filepath.Base(path), st.Size())
	if err != nil {
		fh.Close()
		return err
	}
	go func() {
		defer fh.Close()
		start(to, fh)
	}()
	return nil
}

// sendBegin занимает «отправку» (одна за раз); start передаёт данные и записывает итог.
func (a *App) sendBegin(name string, size int64) (start func(to string, r io.Reader) error, err error) {
	b := a.fileBox()
	if b == nil {
		return nil, errors.New("в этой сборке нет передачи файлов")
	}
	if size <= 0 {
		return nil, errors.New("файл пустой")
	}
	name = cleanFileName(name)
	f := &a.files
	f.mu.Lock()
	if f.sending != "" {
		busy := f.sending
		f.mu.Unlock()
		return nil, errors.New("подождите: ещё отправляется «" + busy + "»")
	}
	f.sending, f.sent, f.total, f.sendErr, f.sendOK = name, 0, size, "", ""
	f.mu.Unlock()
	return func(to string, r io.Reader) error {
		err := b.Send(to, name, &progressReader{r: bufio.NewReaderSize(r, 256<<10), f: f}, size)
		f.mu.Lock()
		f.sending = ""
		if err != nil {
			f.sendErr = "«" + name + "» не отправлен: " + shortErr(err)
		} else {
			f.sendOK = "«" + name + "» отправлен"
		}
		f.mu.Unlock()
		if err != nil {
			a.logf("Файл «%s» не отправлен: %v", name, err)
		} else {
			a.logf("Файл «%s» отправлен", name)
		}
		return err
	}, nil
}

type progressReader struct {
	r io.Reader
	f *filesState
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.f.mu.Lock()
		p.f.sent += int64(n)
		p.f.mu.Unlock()
	}
	return n, err
}

// filesPeers — список получателей (с сервера).
func (a *App) filesPeers() ([]FilePeer, error) {
	b := a.fileBox()
	if b == nil {
		return nil, errors.New("в этой сборке нет передачи файлов")
	}
	p, err := b.Peers()
	if err == nil {
		a.files.mu.Lock()
		a.files.peers = p
		a.files.mu.Unlock()
	}
	return p, err
}

// filesStateMap — для интерфейса (ключ "files" в /api/state).
func (a *App) filesStateMap() map[string]any {
	if !filesAvailable() {
		return nil
	}
	f := &a.files
	f.mu.Lock()
	defer f.mu.Unlock()
	m := map[string]any{"recv": append([]FileRecv(nil), f.recv...), "seq": f.recvSeq, "dir": downloadsDir()}
	if f.sending != "" {
		m["sending"] = f.sending
		m["sent"], m["total"] = f.sent, f.total
	}
	if f.sendErr != "" {
		m["error"] = f.sendErr
	}
	if f.sendOK != "" {
		m["ok"] = f.sendOK
	}
	if h := a.eng.HomeNets(); len(h) > 0 {
		m["home"] = formatNets(h)
	}
	return m
}

// ---------------------------------------------------------------------------
// Домашняя сеть разработчика: раз в 5 минут спросить у сервера подсети.

func (a *App) homeLoop() {
	if !filesAvailable() || a.eng.Direct == nil {
		return
	}
	if p := parseNets(a.settings().HomeNets); len(p) > 0 {
		a.applyHome(p, false)
	}
	time.Sleep(5 * time.Second)
	for {
		if a.dev.localBox() == nil && !a.dev.ExitOn() { // на сервере и на самом компьютере-выходе — не нужно
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			c, err := a.eng.Direct.socks(ctx, homeHost, 1, false)
			cancel()
			if err == nil {
				_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
				line, _ := bufio.NewReader(io.LimitReader(c, 512)).ReadString('\n')
				c.Close()
				if p := parseNets(line); len(p) > 0 {
					a.applyHome(p, true)
				}
			}
		}
		time.Sleep(5 * time.Minute)
	}
}

func (a *App) applyHome(p []netip.Prefix, announce bool) {
	if !a.eng.SetHomeNets(p) {
		return
	}
	s := formatNets(p)
	old := sysProxyHome.Swap(&p)
	a.mu.Lock()
	changed := a.s.HomeNets != s
	a.s.HomeNets = s
	sys, port := a.s.SysProxy, a.s.Port
	a.mu.Unlock()
	if changed {
		a.save()
	}
	if announce && changed {
		a.logf("Домашняя сеть разработчика: %s — в режиме «Ебаная Чукотка» открывается через сервер", s)
		a.machineLine("@home\t" + s)
	}
	if sys && a.eng.Running() && (old == nil || formatNets(*old) != s) {
		_ = SetSystemProxy(port) // Windows: домашняя сеть — через прокси, а не мимо
	}
}
