//go:build dev

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLANHelpers(t *testing.T) {
	for h, want := range map[string]bool{"192.168.8.1": true, "10.1.2.3": true, "127.0.0.1": false, "8.8.8.8": false,
		"nas.local": true, "router.lan": true, "example.com": false, "100.64.1.1": false, "0.0.0.0": false} {
		if lanHost(h) != want {
			t.Errorf("lanHost(%s) != %v", h, want)
		}
	}
	p := parseNets("192.168.8.0/24, 8.8.8.0/24,127.0.0.0/8,10.5.0.0/16,мусор")
	if got := formatNets(p); got != "192.168.8.0/24,10.5.0.0/16" {
		t.Fatalf("parseNets: %s", got)
	}
	e := NewEngine(nil, t.Logf)
	if !e.SetHomeNets(p) || e.SetHomeNets(p) {
		t.Fatal("SetHomeNets: признак изменения")
	}
	if !e.inHome("192.168.8.77") || e.inHome("192.168.9.1") || e.inHome("example.com") {
		t.Fatal("inHome")
	}
	b := proxyBypass(nil)
	if !strings.Contains(b, ";192.168.*;") || !strings.Contains(b, ";172.31.*;") || !strings.HasSuffix(b, "<local>") {
		t.Fatalf("исключения без домашней сети: %s", b)
	}
	b = proxyBypass([]netip.Prefix{netip.MustParsePrefix("192.168.8.0/24"), netip.MustParsePrefix("172.20.0.0/16")})
	if strings.Contains(b, "192.168.*") || strings.Contains(b, "192.168.8.*") || !strings.Contains(b, ";192.168.7.*;192.168.9.*;") ||
		strings.Contains(b, "172.20.") || !strings.Contains(b, ";172.19.*;172.21.*;") || !strings.Contains(b, ";10.*;") {
		t.Fatalf("исключения с домашней сетью: %.300s…", b)
	}
	if cleanFileName(`..\..\Windows\evil:"x".exe`) != `evil__x_.exe` || cleanFileName("  ") != "файл" {
		t.Fatalf("cleanFileName: %q", cleanFileName(`..\..\Windows\evil:"x".exe`))
	}
}

// Домашняя сеть: пользователь Privat Version → сервер → компьютер-выход → устройство в его сети.
// Сервер сам в свою локальную сеть не пускает; без выхода — отказ, а не «из сервера».
func TestHomeLANAndFiles(t *testing.T) {
	shareAllowLocal, lanLoopbackOK = false, true
	defer func() { shareAllowLocal, lanLoopbackOK = true, false }()
	oldHash := devPassHash
	defer func() { devPassHash = oldHash }()
	devPassHash = hex.EncodeToString(pbkdf2SHA256([]byte("testpass123"), []byte(devPassSalt), 1))
	mk := func() *App {
		dir := t.TempDir()
		a := &App{dir: dir}
		a.s = defaultSettings()
		a.s.Route = RouteDPI
		a.res = NewResolver("cloudflare", t.Logf)
		a.eng = NewEngine(a.res, t.Logf)
		a.tor = NewTor(t.Logf)
		a.warp = NewWarp(dir, t.Logf)
		a.ads = NewAdBlock(dir, nil)
		a.jr = newJournal(dir)
		return a
	}
	srvApp := mk()
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srvApp.s.DevDirectPort = ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	srv := newDevServer(srvApp)
	srvApp.dev = srv
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	_, fp, tok, _ := srv.directIdentity()
	old := devDirectCode
	defer func() { devDirectCode = old }()
	devDirectCode = fmt.Sprintf("d1:127.0.0.1:%d:%s:%s", srvApp.s.DevDirectPort, fp, tok)

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "home-nas") }))
	defer site.Close()
	_, sp, _ := net.SplitHostPort(strings.TrimPrefix(site.URL, "http://"))
	pn, _ := strconv.Atoi(sp)

	dlA := NewDirectLink(t.TempDir(), t.Logf)
	dlA.Info = func() string { return devInfo("Телефон Эдика", "1.2.3.4", "RU", "Анадырь") }
	dlB := NewDirectLink(t.TempDir(), t.Logf)
	dlB.Info = func() string { return devInfo("Старый", "5.6.7.8", "KZ", "Алматы") }
	get := func(dl *DevLink, host string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		c, err := dl.socks(ctx, host, pn, false)
		if err != nil {
			return "", err
		}
		defer c.Close()
		io.WriteString(c, "GET / HTTP/1.0\r\nHost: x\r\n\r\n")
		b, _ := io.ReadAll(c)
		return string(b), nil
	}
	// выхода нет — домашней сети нет, и сервер не открывает свою
	if b, err := get(dlA, "127.0.0.1"); err == nil {
		t.Fatalf("без выхода пустил в локальную сеть сервера: %q", b)
	}

	kz := newDevServer(mk())
	if err := kz.StartExit(); err != nil {
		t.Fatal(err)
	}
	defer kz.StopExit()
	for i := 0; i < 100 && !srv.exitRecent(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	before := kz.agent.eng.total.Load()
	b, err := get(dlA, "127.0.0.1")
	if err != nil || !strings.Contains(b, "home-nas") {
		t.Fatalf("домашняя сеть через выход: %q %v", b, err)
	}
	if kz.agent.eng.total.Load() == before {
		t.Fatal("соединение с домашней сетью прошло не через компьютер-выход")
	}
	// порты самой программы на компьютере-выходе закрыты
	kz.a.s.Port = pn
	if b, err := get(dlA, "127.0.0.1"); err == nil {
		t.Fatalf("пустил к порту программы на компьютере-выходе: %q", b)
	}
	kz.a.s.Port = 8881
	// Happ — без домашней сети и без файлов
	if hc := srv.checkHapp(happHash(srv.happKey())); hc == nil || hc.LAN || hc.ID != "" {
		t.Fatalf("Happ: %+v", hc)
	}
	// список домашних подсетей (у тестовой машины его может не быть — проверяем, что ответ есть)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	c, err := dlA.socks(ctx, homeHost, 1, false)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	line, _ := io.ReadAll(c)
	c.Close()
	if want := formatNets(localNets()) + "\n"; string(line) != want {
		t.Fatalf("домашние подсети: %q, а у выхода %q", line, want)
	}

	// ---- файлы ----
	boxA, boxB := remoteBox{dlA}, remoteBox{dlB}
	if _, err := boxB.Inbox(); err != nil { // B впервые на связи
		t.Fatal(err)
	}
	peers, err := boxA.Peers()
	if err != nil {
		t.Fatal(err)
	}
	var toB string
	for _, p := range peers {
		if p.Name == "Старый" && p.Place == "Алматы, Казахстан" && p.Online {
			toB = p.ID
		}
		if p.ID == dlA.id {
			t.Fatal("в списке получателей — сам отправитель")
		}
	}
	if toB == "" || peers[0].ID != boxServerID {
		t.Fatalf("получатели: %+v", peers)
	}
	data := bytes.Repeat([]byte("Чукотка→Казахстан "), 50000)
	if err := boxA.Send(toB, "../отчёт.pdf", bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	if err := boxA.Send("нет-такого", "x", bytes.NewReader(data), int64(len(data))); err == nil {
		t.Fatal("отправил несуществующему получателю")
	}
	// B получает через приложение: сразу в «Загрузки» (здесь — своя папка)
	bApp := mk()
	bApp.eng.Direct = dlB
	inbox := t.TempDir()
	bApp.files.inboxDir = inbox
	items, err := boxB.Inbox()
	if err != nil || len(items) != 1 || items[0].Name != "отчёт.pdf" || items[0].From != "Телефон Эдика" || items[0].Size != int64(len(data)) {
		t.Fatalf("входящие B: %+v %v", items, err)
	}
	bApp.receiveFile(boxB, items[0])
	got, err := os.ReadFile(inbox + "/отчёт.pdf")
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("файл у получателя: %d байт, %v", len(got), err)
	}
	if items, _ := boxB.Inbox(); len(items) != 0 {
		t.Fatalf("после получения файл остался на сервере: %+v", items)
	}
	bApp.mu.Lock()
	logs := strings.Join(bApp.logs, "\n")
	bApp.mu.Unlock()
	if !strings.Contains(logs, "@file\t"+inbox+"/отчёт.pdf\tотчёт.pdf\tТелефон Эдика") {
		t.Fatalf("строка для Android: %s", logs)
	}
	// повтор того же имени — «(2)»
	if err := boxA.Send(toB, "отчёт.pdf", bytes.NewReader([]byte("v2")), 2); err != nil {
		t.Fatal(err)
	}
	items, _ = boxB.Inbox()
	bApp.receiveFile(boxB, items[0])
	if b, _ := os.ReadFile(inbox + "/отчёт (2).pdf"); string(b) != "v2" {
		t.Fatalf("второй файл: %q", b)
	}
	// сервер (разработчик) → A, и A → сервер
	lb := srv.localBox()
	if err := lb.Send(dlA.id, "привет.txt", strings.NewReader("hi"), 2); err != nil {
		t.Fatal(err)
	}
	items, _ = boxA.Inbox()
	if len(items) != 1 || items[0].From != "Сервер разработчика" {
		t.Fatalf("от сервера: %+v", items)
	}
	var buf bytes.Buffer
	if err := boxA.Get(items[0].ID, &buf); err != nil || buf.String() != "hi" {
		t.Fatalf("получение от сервера: %q %v", buf.String(), err)
	}
	if err := boxB.Get(items[0].ID, io.Discard); err == nil {
		t.Fatal("B скачал чужой файл")
	}
	if err := boxA.Send(boxServerID, "фото.jpg", strings.NewReader("jpg"), 3); err != nil {
		t.Fatal(err)
	}
	if it, _ := lb.Inbox(); len(it) != 1 || it[0].From != "Телефон Эдика" {
		t.Fatalf("входящие сервера: %+v", it)
	}
	// после перезапуска сервера ящик и список получателей на месте
	srv2 := newDevServer(srvApp)
	if it := srv2.boxInbox(boxServerID); len(it) != 1 {
		t.Fatalf("после перезапуска: %+v", it)
	}
	if p := srv2.boxPeers(boxServerID); len(p) != 2 {
		t.Fatalf("получатели после перезапуска: %+v", p)
	}
}

func happHash(k string) string {
	s := sha256.Sum224([]byte(k))
	return hex.EncodeToString(s[:])
}

// Android: приложение шлёт запросы к ящику через HTTP-прокси ядра (http://files.aristonet/…).
func TestFilesThroughLocalProxy(t *testing.T) {
	oldHash := devPassHash
	defer func() { devPassHash = oldHash }()
	devPassHash = hex.EncodeToString(pbkdf2SHA256([]byte("testpass123"), []byte(devPassSalt), 1))
	dir := t.TempDir()
	srvApp := &App{dir: dir}
	srvApp.s = defaultSettings()
	srvApp.res = NewResolver("cloudflare", t.Logf)
	srvApp.eng = NewEngine(srvApp.res, t.Logf)
	srvApp.tor, srvApp.warp, srvApp.ads, srvApp.jr = NewTor(t.Logf), NewWarp(dir, t.Logf), NewAdBlock(dir, nil), newJournal(dir)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	srvApp.s.DevDirectPort = ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	srv := newDevServer(srvApp)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	_, fp, tok, _ := srv.directIdentity()
	old := devDirectCode
	defer func() { devDirectCode = old }()
	devDirectCode = fmt.Sprintf("d1:127.0.0.1:%d:%s:%s", srvApp.s.DevDirectPort, fp, tok)

	phone := NewEngine(NewResolver("cloudflare", t.Logf), t.Logf)
	phone.Direct = NewDirectLink(t.TempDir(), t.Logf)
	phone.Direct.Info = func() string { return devInfo("Телефон", "", "RU", "") }
	if err := phone.Start(0); err != nil {
		t.Fatal(err)
	}
	defer phone.Stop()
	pu, _ := url.Parse("http://" + phone.ln.Addr().String())
	hc := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}
	resp, err := hc.Get("http://" + filesHost + "/peers")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(b), "Сервер разработчика") {
		t.Fatalf("список через прокси: %d %s", resp.StatusCode, b)
	}
	body := strings.Repeat("x", 300000)
	resp, err = hc.Post("http://"+filesHost+"/send?to=server&name="+url.QueryEscape("видео.mp4"), "application/octet-stream", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("отправка через прокси: %d %s", resp.StatusCode, b)
	}
	if it := srv.boxInbox(boxServerID); len(it) != 1 || it[0].Size != int64(len(body)) || it[0].Name != "видео.mp4" {
		t.Fatalf("на сервере: %+v", it)
	}
}
