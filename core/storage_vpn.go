//go:build dev

package main

// Подписка VPN для бота «Хранилища»: файлы по ссылкам сервер берёт из Telegram через самый быстрый
// сервер подписки, а не через Tor. Остальной интернет сервера не меняется.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
)

const storVPNRoute = "через VPN"

type storVPN struct {
	s    *storTG
	file string

	mu       sync.Mutex
	conf     storVPNConf
	best     *VPNServer
	bestInfo string
	state    string
	checking bool
	wake     chan bool // true — перепроверить все серверы
	fetched  time.Time
	pings    map[string]string // ответ каждого сервера: «120 мс» или «не отвечает»
	sel      int               // растёт при каждом ручном выборе
	paused   bool              // прошлый раз программа упала вместе с VPN — сами не включаем
}

type storVPNConf struct {
	Sub     string      `json:"sub,omitempty"`
	Servers []VPNServer `json:"servers,omitempty"`
	Last    string      `json:"last,omitempty"` // сервер, который работал в прошлый раз
	Pick    string      `json:"pick,omitempty"` // сервер, выбранный вручную (пусто — самый быстрый)
	PickNm  string      `json:"pick_name,omitempty"`
	HWID    string      `json:"hwid,omitempty"`
}

func newStorVPN(s *storTG, dir string) *storVPN {
	v := &storVPN{s: s, file: filepath.Join(dir, "vpn.json"), wake: make(chan bool, 1), pings: map[string]string{}}
	if b, err := os.ReadFile(v.file); err == nil {
		json.Unmarshal(b, &v.conf)
	}
	if _, err := os.Stat(v.mark()); err == nil && len(v.conf.Servers) > 0 {
		v.paused = true
		os.Remove(v.mark())
		return v
	}
	for i := range v.conf.Servers { // до первой проверки — тот, что работал в прошлый раз
		if v.conf.Servers[i].ID == v.conf.Last {
			v.best = &v.conf.Servers[i]
		}
	}
	return v
}

func (v *storVPN) saveLocked() error {
	b, _ := json.MarshalIndent(v.conf, "", " ")
	if err := os.WriteFile(v.file+".tmp", b, 0600); err != nil {
		return err
	}
	return os.Rename(v.file+".tmp", v.file)
}

// mark — метка «VPN только что запущен». Если программа упала, не успев её убрать, в следующий раз
// VPN сам не включится: иначе она падала бы при каждом запуске.
func (v *storVPN) mark() string { return v.file + ".start" }

const storVPNProof = 3 * time.Minute

func (v *storVPN) guard() {
	if os.WriteFile(v.mark(), []byte("1"), 0600) == nil {
		time.AfterFunc(storVPNProof, func() { os.Remove(v.mark()) })
	}
}

// storSafe — сбой в чужом сервере или библиотеке не должен ронять всю программу.
func storSafe(s *storTG, what string, err *error) {
	if r := recover(); r != nil {
		e := fmt.Errorf("внутренняя ошибка: %v", r)
		if err != nil {
			*err = e
		}
		if s != nil {
			s.log("VPN: %s: %v\n%s", what, r, debug.Stack())
		}
	}
}

func (v *storVPN) on() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.best != nil
}

// Status — строка для окна.
func (v *storVPN) Status() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.conf.Servers) == 0 {
		if v.state != "" {
			return v.state
		}
		return "подписка не добавлена"
	}
	if v.paused {
		return "выключен: прошлый раз программа аварийно закрылась сразу после его включения. Нажмите «Проверить», чтобы включить снова"
	}
	if v.checking {
		return fmt.Sprintf("проверяю серверы (%d)…", len(v.conf.Servers))
	}
	if v.best == nil {
		return "ни один сервер подписки не пропускает к Telegram" + v.state
	}
	st := "работает через «" + v.best.Name + "»" + v.bestInfo
	if p := v.pickLocked(); p != nil && p.ID != v.best.ID {
		st += ". Выбранный вами «" + p.Name + "» не отвечает, вернусь на него, когда он заработает"
	}
	return st
}

// pickLocked — выбранный вручную сервер. После обновления подписки ссылка могла измениться — ищем по имени.
func (v *storVPN) pickLocked() *VPNServer {
	if v.conf.Pick == "" {
		return nil
	}
	for _, byName := range []bool{false, true} {
		for i := range v.conf.Servers {
			x := &v.conf.Servers[i]
			if !byName && x.ID == v.conf.Pick || byName && v.conf.PickNm != "" && x.Name == v.conf.PickNm {
				return x
			}
		}
	}
	return nil
}

// storVPNRow — строка списка серверов в окне.
type storVPNRow struct {
	ID, Name, Ping string
	Picked, Used   bool
}

// List — серверы подписки; auto — сервер выбирает программа.
func (v *storVPN) List() (rows []storVPNRow, auto bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	p := v.pickLocked()
	for _, x := range v.conf.Servers {
		rows = append(rows, storVPNRow{ID: x.ID, Name: x.Name, Ping: v.pings[x.ID], Picked: p != nil && p.ID == x.ID, Used: v.best != nil && v.best.ID == x.ID})
	}
	return rows, p == nil
}

// Select — выбрать сервер вручную; пусто — снова самый быстрый. Ждёт проверки сервера.
func (v *storVPN) Select(id string) error {
	if id == "" {
		v.mu.Lock()
		v.conf.Pick, v.conf.PickNm = "", ""
		v.sel++
		v.saveLocked()
		v.mu.Unlock()
		v.Check()
		return nil
	}
	var x *VPNServer
	v.mu.Lock()
	for i := range v.conf.Servers {
		if v.conf.Servers[i].ID == id {
			c := v.conf.Servers[i]
			x = &c
		}
	}
	v.mu.Unlock()
	if x == nil {
		return errors.New("этого сервера больше нет в подписке")
	}
	v.guard()
	d, err := storVPNProbe(context.Background(), x.Link)
	if err != nil {
		v.ping(id, 0, err)
		return errors.New("через «" + x.Name + "» Telegram не отвечает (" + shortNetErr(err) + "). Выберите другой сервер")
	}
	v.ping(id, d, nil)
	v.mu.Lock()
	v.conf.Pick, v.conf.PickNm, v.conf.Last = x.ID, x.Name, x.ID
	v.sel++
	v.paused, v.checking, v.state = false, false, ""
	v.best, v.bestInfo = x, ", выбран вами"
	err = v.saveLocked()
	v.mu.Unlock()
	v.s.log("VPN: %s", v.Status())
	v.s.reconnect()
	return err
}

func (v *storVPN) ping(id string, d time.Duration, err error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err != nil {
		v.pings[id] = "не отвечает"
	} else {
		v.pings[id] = fmt.Sprintf("отвечает, %d мс", d.Milliseconds())
	}
}

// clients — способы скачать саму подписку: напрямую, а если её сайт закрыт — через обходные пути программы.
func (v *storVPN) clients() []*http.Client {
	out := []*http.Client{{Timeout: 20 * time.Second}}
	if v.s.routesFn != nil {
		for _, r := range v.s.routesFn() {
			if r.name != storVPNRoute {
				out = append(out, &http.Client{Timeout: 40 * time.Second, Transport: &http.Transport{DialContext: r.dial, DisableKeepAlives: true}})
			}
		}
	}
	return out
}

func (v *storVPN) load(sub string) ([]VPNServer, error) {
	v.mu.Lock()
	if v.conf.HWID == "" {
		b := make([]byte, 8)
		rand.Read(b)
		v.conf.HWID = hex.EncodeToString(b)
	}
	id := v.conf.HWID
	v.mu.Unlock()
	var first error
	for _, hc := range v.clients() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		l, err := fetchVPNSub(ctx, hc, sub, id)
		cancel()
		if err == nil {
			return l, nil
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

func storVPNUsable(l []VPNServer) (out []VPNServer, why string) {
	for _, x := range l {
		if x.Note != "" || x.Proto == "mtproxy" {
			if why == "" {
				why = x.Note
			}
			continue
		}
		out = append(out, x)
	}
	if why == "" {
		why = "такие серверы не поддерживаются"
	}
	return
}

// Set — подписка (https://…) или ссылки серверов из буфера обмена. Ждёт загрузки подписки.
func (v *storVPN) Set(text string) (int, error) {
	text = strings.TrimSpace(text)
	low := strings.ToLower(text)
	var list []VPNServer
	sub := ""
	switch {
	case text == "":
		return 0, errors.New("буфер обмена пуст. Скопируйте ссылку на подписку VPN (начинается с https://) и нажмите ещё раз")
	case strings.HasPrefix(low, "happ://"):
		return 0, errors.New("эта ссылка зашифрована для приложения Happ, прочитать её может только Happ. Нужна обычная ссылка на подписку, https://…")
	case (strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "http://")) && !strings.ContainsAny(text, " \n\r") && !strings.HasPrefix(low, "https://t.me/proxy"):
		sub = text
		l, err := v.load(sub)
		if err != nil {
			return 0, err
		}
		list = l
	default:
		list = parseVPNList(text)
		if len(list) == 0 {
			return 0, errors.New("это не похоже на подписку VPN. Скопируйте ссылку вида https://… (как для Happ или v2rayNG) или сами серверы: vless://, trojan://, ss://")
		}
	}
	ok, why := storVPNUsable(list)
	if len(ok) == 0 {
		return 0, errors.New("в подписке нет подходящих серверов: " + why)
	}
	v.mu.Lock()
	v.conf.Sub, v.conf.Servers, v.conf.Last = sub, ok, ""
	v.sel++
	v.best, v.bestInfo, v.state, v.fetched, v.paused = nil, "", "", time.Now(), false
	v.checking = true
	err := v.saveLocked()
	v.mu.Unlock()
	if err != nil {
		return 0, err
	}
	v.Check()
	return len(ok), nil
}

// Clear — убрать подписку; бот переходит на прежние пути.
func (v *storVPN) Clear() {
	v.mu.Lock()
	was := v.best != nil
	v.conf = storVPNConf{HWID: v.conf.HWID}
	v.sel++
	v.best, v.bestInfo, v.state, v.checking = nil, "", "", false
	v.saveLocked()
	v.mu.Unlock()
	if was {
		v.s.reconnect()
	}
}

// Check — перепроверить все серверы сейчас.
func (v *storVPN) Check() {
	v.mu.Lock()
	if len(v.conf.Servers) > 0 {
		v.checking, v.paused = true, false
	}
	v.mu.Unlock()
	select {
	case v.wake <- true:
	default:
	}
}

func (v *storVPN) dial(ctx context.Context, network, addr string) (conn net.Conn, err error) {
	defer storSafe(v.s, "соединение", &err)
	v.mu.Lock()
	b := v.best
	v.mu.Unlock()
	if b == nil {
		return nil, errors.New("нет рабочего сервера VPN")
	}
	d, err := vpnDialer(b.Link)
	if err != nil {
		return nil, err
	}
	c, err := d(ctx, network, addr)
	if err != nil && ctx.Err() == nil {
		select { // сервер перестал отвечать — проверить, не дожидаясь срока
		case v.wake <- false:
		default:
		}
	}
	return c, err
}

// run — проверка при запуске и раз в 30 минут; подписка обновляется раз в 12 часов.
func (v *storVPN) run(ctx context.Context) {
	all := true
	for {
		v.round(ctx, all)
		select {
		case <-ctx.Done():
			return
		case all = <-v.wake:
			if !all { // не чаще раза в полминуты
				select {
				case <-ctx.Done():
					return
				case <-time.After(30 * time.Second):
				}
			}
		case <-time.After(30 * time.Minute):
			all = false
		}
	}
}

func (v *storVPN) round(ctx context.Context, all bool) {
	defer storSafe(v.s, "проверка", nil)
	v.mu.Lock()
	sub, n, cur, stale, paused := v.conf.Sub, len(v.conf.Servers), v.best, time.Since(v.fetched) > 12*time.Hour, v.paused
	v.mu.Unlock()
	if n == 0 || paused {
		return
	}
	v.guard()
	// Сначала — выбранный вручную
	v.mu.Lock()
	var pick *VPNServer
	if p := v.pickLocked(); p != nil {
		c := *p
		pick = &c
	}
	sel := v.sel
	v.mu.Unlock()
	if pick != nil {
		d, err := storVPNProbe(ctx, pick.Link)
		if err != nil {
			d, err = storVPNProbe(ctx, pick.Link)
		}
		v.ping(pick.ID, d, err)
		if err == nil {
			v.mu.Lock()
			if v.sel != sel || ctx.Err() != nil {
				v.mu.Unlock()
				return
			}
			changed := v.best == nil || v.best.ID != pick.ID
			v.best, v.bestInfo, v.state, v.checking = pick, ", выбран вами", "", false
			v.conf.Last = pick.ID
			v.saveLocked()
			v.mu.Unlock()
			if changed {
				v.s.log("VPN: %s", v.Status())
			}
			if changed || v.s.route() != storVPNRoute {
				v.s.reconnect()
			}
			if all { // заодно обновить список: кто отвечает
				v.mu.Lock()
				list := append([]VPNServer(nil), v.conf.Servers...)
				v.mu.Unlock()
				storVPNProbeAll(ctx, list, v.ping)
			}
			return
		}
	}
	if !all && cur != nil {
		if _, err := storVPNProbe(ctx, cur.Link); err == nil {
			if v.s.route() != storVPNRoute { // VPN жив, а бот ушёл на медленный путь — вернуть
				v.s.reconnect()
			}
			return
		}
	}
	if sub != "" && stale {
		if l, err := v.load(sub); err == nil {
			if ok, _ := storVPNUsable(l); len(ok) > 0 {
				v.mu.Lock()
				if v.conf.Sub == sub {
					v.conf.Servers, v.fetched = ok, time.Now()
					v.saveLocked()
				}
				v.mu.Unlock()
			}
		} else {
			v.s.log("VPN: подписка не обновилась: %v", err)
		}
	}
	v.mu.Lock()
	v.checking = true
	list := append([]VPNServer(nil), v.conf.Servers...)
	v.mu.Unlock()
	best, info, why := storVPNPick(ctx, list, v.ping)
	v.mu.Lock()
	v.checking = false
	same := false // подписку могли убрать или заменить, пока шла проверка
	for _, x := range v.conf.Servers {
		same = same || best != nil && x.ID == best.ID
	}
	if best != nil && !same || ctx.Err() != nil || v.sel != sel { // или сервер тем временем выбрали вручную
		v.mu.Unlock()
		return
	}
	changed := (best == nil) != (v.best == nil) || best != nil && v.best.ID != best.ID
	v.best, v.bestInfo, v.state = best, info, ""
	if best == nil {
		if why != "" {
			v.state = " (" + why + ")"
		}
	} else {
		v.conf.Last = best.ID
	}
	v.saveLocked()
	v.mu.Unlock()
	v.s.log("VPN: %s", v.Status())
	if changed || best != nil && v.s.route() != storVPNRoute {
		v.s.reconnect()
	}
}

type storVPNRes struct {
	i     int
	d     time.Duration
	speed float64
	err   error
}

// storVPNProbeAll — ответ Telegram через каждый сервер; report сообщает о каждом сразу.
func storVPNProbeAll(ctx context.Context, list []VPNServer, report func(string, time.Duration, error)) []storVPNRes {
	out := make([]storVPNRes, len(list))
	sem := make(chan struct{}, 4) // сервер слабый: не все сразу
	var wg sync.WaitGroup
	for i := range list {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			d, err := storVPNProbe(ctx, list[i].Link)
			out[i] = storVPNRes{i: i, d: d, err: err}
			if report != nil && ctx.Err() == nil {
				report(list[i].ID, d, err)
			}
		}()
	}
	wg.Wait()
	return out
}

// storVPNPick — серверы, через которые Telegram отвечает; из шести самых близких — тот, что быстрее качает.
func storVPNPick(ctx context.Context, list []VPNServer, report func(string, time.Duration, error)) (best *VPNServer, info, why string) {
	out := storVPNProbeAll(ctx, list, report)
	var ok []storVPNRes
	for _, r := range out {
		if r.err == nil {
			ok = append(ok, r)
		} else if why == "" {
			why = shortNetErr(r.err)
		}
	}
	if len(ok) == 0 {
		return nil, "", why
	}
	sort.SliceStable(ok, func(a, b int) bool { return ok[a].d < ok[b].d })
	top := ok
	if len(top) > 6 {
		top = top[:6]
	}
	for k := range top { // по одному, чтобы не мешали друг другу
		top[k].speed = storVPNSpeed(ctx, list[top[k].i].Link)
	}
	w := top[0]
	for _, r := range top[1:] {
		if r.speed > w.speed*1.15 { // близкие по скорости — берём тот, что ближе
			w = r
		}
	}
	if w.speed > 0 {
		info = fmt.Sprintf(", %.1f МБ/с", w.speed/1e6)
	}
	info += fmt.Sprintf(", отвечают %d из %d", len(ok), len(list))
	return &list[w.i], info, ""
}

// storVPNDC — сервер Telegram для проверки (в тестах — подделка).
var storVPNDC = "149.154.167.51:443"

// storVPNProbe — настоящий ответ Telegram через сервер: первый шаг протокола MTProto.
func storVPNProbe(ctx context.Context, link string) (took time.Duration, err error) {
	defer storSafe(nil, "", &err)
	d, err := vpnDialer(link)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	t := time.Now()
	c, err := d(ctx, "tcp", storVPNDC)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	c.SetDeadline(t.Add(12 * time.Second))
	nonce := make([]byte, 16)
	rand.Read(nonce)
	var b bytes.Buffer
	b.Write([]byte{0xee, 0xee, 0xee, 0xee}) // «intermediate»: длина + данные
	binary.Write(&b, binary.LittleEndian, uint32(40))
	binary.Write(&b, binary.LittleEndian, uint64(0))
	binary.Write(&b, binary.LittleEndian, uint64(time.Now().Unix())<<32)
	binary.Write(&b, binary.LittleEndian, uint32(20))
	binary.Write(&b, binary.LittleEndian, uint32(0xbe7e8ef1)) // req_pq_multi
	b.Write(nonce)
	if _, err := c.Write(b.Bytes()); err != nil {
		return 0, err
	}
	h := make([]byte, 4+20+4+16)
	if _, err := io.ReadFull(c, h); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			err = errors.New("сервер закрыл соединение")
		}
		return 0, err
	}
	if binary.LittleEndian.Uint32(h[24:]) != 0x05162463 || !bytes.Equal(h[28:44], nonce) {
		return 0, errors.New("вместо Telegram ответил кто-то другой")
	}
	return time.Since(t), nil
}

// Адреса без https: серверы VLESS с Vision передают шифрованные сайты особым способом, который для Telegram не нужен.
var storVPNSpeedURLs = []string{"http://speed.cloudflare.com/__down?bytes=8000000", "http://cachefly.cachefly.net/10mb.test"}

// storVPNSpeed — байт в секунду, замер не дольше 6 секунд; 0 — не получилось.
func storVPNSpeed(ctx context.Context, link string) float64 {
	for _, u := range storVPNSpeedURLs {
		if v := storVPNSpeedOf(ctx, link, u); v > 0 {
			return v
		}
	}
	return 0
}

func storVPNSpeedOf(ctx context.Context, link, from string) float64 {
	defer storSafe(nil, "", nil)
	d, err := vpnDialer(link)
	if err != nil {
		return 0
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tr := &http.Transport{DialContext: d, DisableKeepAlives: true}
	req, _ := http.NewRequestWithContext(ctx, "GET", from, nil)
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0
	}
	t := time.Now()
	stop := time.AfterFunc(6*time.Second, cancel)
	defer stop.Stop()
	n, _ := io.Copy(io.Discard, resp.Body)
	if n < 64<<10 {
		return 0
	}
	return float64(n) / (time.Since(t).Seconds() + 0.001)
}

// ---------- Для окна сервера ----------

func (s *storTG) VPNStatus() string               { return s.vpn.Status() }
func (s *storTG) SetVPN(text string) (int, error) { return s.vpn.Set(text) }
func (s *storTG) ClearVPN()                       { s.vpn.Clear() }
func (s *storTG) VPNList() ([]storVPNRow, bool)   { return s.vpn.List() }
func (s *storTG) SelectVPN(id string) error       { return s.vpn.Select(id) }
func (s *storTG) CheckVPN()                       { s.vpn.Check() }

func (s *storTG) route() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.curRoute
}

// reconnect — подключить бота заново, начиная с первого (лучшего) пути.
func (s *storTG) reconnect() {
	s.mu.Lock()
	s.goodRoute, s.again = "", true
	c := s.attempt
	s.mu.Unlock()
	if c != nil {
		c()
	}
	select {
	case s.kick <- struct{}{}:
	default:
	}
}
