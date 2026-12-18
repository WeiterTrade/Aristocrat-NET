//go:build dev

package main

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// devSocks — сервер «VPN» для проверки: socks5, пауза перед ответом и ограничение скорости.
func devSocks(t *testing.T, delay time.Duration, chunk int, dead *int32) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if dead != nil && atomic.LoadInt32(dead) != 0 {
					return
				}
				b := make([]byte, 256)
				io.ReadFull(c, b[:2])
				io.ReadFull(c, b[:b[1]])
				c.Write([]byte{5, 0})
				io.ReadFull(c, b[:4])
				host := ""
				if b[3] == 1 {
					io.ReadFull(c, b[:4])
					host = net.IP(b[:4]).String()
				} else {
					io.ReadFull(c, b[:1])
					n := int(b[0])
					io.ReadFull(c, b[:n])
					host = string(b[:n])
				}
				io.ReadFull(c, b[:2])
				time.Sleep(delay)
				d, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(b[:2])))))
				if err != nil {
					return
				}
				defer d.Close()
				c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				go func() { io.Copy(d, c); d.Close() }()
				buf := make([]byte, chunk)
				for {
					n, err := d.Read(buf)
					if n > 0 {
						if _, e := c.Write(buf[:n]); e != nil {
							return
						}
						time.Sleep(time.Millisecond)
					}
					if err != nil {
						return
					}
				}
			}()
		}
	}()
	return l.Addr().String()
}

// devDC — «Telegram»: отвечает на первый шаг протокола.
func devDC(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b := make([]byte, 48)
				if _, err := io.ReadFull(c, b); err != nil || binary.LittleEndian.Uint32(b[28:]) != 0xbe7e8ef1 {
					return
				}
				out := make([]byte, 84)
				binary.LittleEndian.PutUint32(out, 80)
				binary.LittleEndian.PutUint32(out[24:], 0x05162463)
				copy(out[28:], b[32:48])
				c.Write(out)
				time.Sleep(50 * time.Millisecond)
			}()
		}
	}()
	return l.Addr().String()
}

func devWait(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if f() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("не дождались: " + what)
}

func TestDevStorVPN(t *testing.T) {
	oldDC, oldURL := storVPNDC, storVPNSpeedURLs
	defer func() { storVPNDC, storVPNSpeedURLs = oldDC, oldURL }()
	storVPNDC = devDC(t)
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, 3<<20)) }))
	defer big.Close()
	storVPNSpeedURLs = []string{big.URL}

	var dead int32
	fast := devSocks(t, 60*time.Millisecond, 64<<10, &dead) // дальше, но качает быстро
	slow := devSocks(t, 0, 4<<10, nil)                      // ближе, но медленный
	links := "socks5://127.0.0.1:1#Мёртвый\nsocks5://" + slow + "#Медленный\nsocks5://" + fast + "#Быстрый\nvmess://e30=\n"
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-HWID") == "" {
			w.WriteHeader(403)
			return
		}
		io.WriteString(w, base64.StdEncoding.EncodeToString([]byte(links)))
	}))
	defer sub.Close()

	dir := t.TempDir()
	s := newStorTG(dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.vpn.run(ctx)

	if s.routes()[0].name != "напрямую" {
		t.Fatal("без подписки пути прежние")
	}
	for _, bad := range []string{"", "просто текст", "happ://crypt/abc", "vmess://e30="} {
		if _, err := s.SetVPN(bad); err == nil {
			t.Fatal("принял: " + bad)
		}
	}
	if n, err := s.SetVPN(" " + sub.URL + "/s\r\n"); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	devWait(t, "выбор сервера", func() bool { return strings.Contains(s.VPNStatus(), "«Быстрый»") })
	t.Log(s.VPNStatus())
	if r := s.routes(); r[0].name != storVPNRoute || len(r) != 2 {
		t.Fatal("VPN должен быть первым путём")
	}
	c, err := s.routes()[0].dial(ctx, "tcp", storVPNDC)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()

	// выбор помнится после перезапуска
	os.Remove(s.vpn.mark())
	if s2 := newStorTG(dir); !s2.vpn.on() || s2.vpn.best.Name != "Быстрый" {
		t.Fatal("забыл сервер")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "vpn.json")); !strings.Contains(string(b), "Быстрый") {
		t.Fatal("не сохранил")
	}

	// ручной выбор: медленный сервер остаётся, хотя есть быстрее; мёртвый не выбирается
	rows, auto := s.VPNList()
	if len(rows) != 3 || !auto || !rows[2].Used || rows[0].Ping != "не отвечает" || !strings.HasPrefix(rows[1].Ping, "отвечает") {
		t.Fatalf("%+v", rows)
	}
	if s.SelectVPN(rows[0].ID) == nil {
		t.Fatal("выбрал мёртвый сервер")
	}
	if err := s.SelectVPN(rows[1].ID); err != nil {
		t.Fatal(err)
	}
	if st := s.VPNStatus(); !strings.Contains(st, "«Медленный», выбран вами") {
		t.Fatal(st)
	}
	s.CheckVPN()
	time.Sleep(1500 * time.Millisecond)
	if rows, auto = s.VPNList(); auto || !rows[1].Picked || !rows[1].Used {
		t.Fatalf("выбор сбился: %+v", rows)
	}
	os.Remove(s.vpn.mark())
	if s2 := newStorTG(dir); s2.vpn.best == nil || s2.vpn.best.Name != "Медленный" {
		t.Fatal("забыл ручной выбор")
	}
	// выбранный умер — временно другой, ожил — снова он
	if err := s.SelectVPN(rows[2].ID); err != nil {
		t.Fatal(err)
	}
	atomic.StoreInt32(&dead, 1)
	s.CheckVPN()
	devWait(t, "временная замена", func() bool {
		return strings.Contains(s.VPNStatus(), "через «Медленный»") && strings.Contains(s.VPNStatus(), "«Быстрый» не отвечает")
	})
	atomic.StoreInt32(&dead, 0)
	s.CheckVPN()
	devWait(t, "возврат на выбранный", func() bool { return strings.Contains(s.VPNStatus(), "через «Быстрый»") })
	if err := s.SelectVPN(""); err != nil {
		t.Fatal(err)
	}
	devWait(t, "снова авто", func() bool {
		_, a := s.VPNList()
		return a && strings.Contains(s.VPNStatus(), "отвечают 2 из 3")
	})

	// сервер умер — берёт другой
	atomic.StoreInt32(&dead, 1)
	s.CheckVPN()
	devWait(t, "замена сервера", func() bool { return strings.Contains(s.VPNStatus(), "«Медленный»") })

	s.ClearVPN()
	if s.vpn.on() || s.routes()[0].name != "напрямую" || s.VPNStatus() != "подписка не добавлена" {
		t.Fatal("не убралась", s.VPNStatus())
	}
}

// Ответ не от Telegram (заглушка провайдера) сервер не засчитывает.
func TestDevStorVPNFakeTelegram(t *testing.T) {
	old := storVPNDC
	defer func() { storVPNDC = old }()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer web.Close()
	storVPNDC = web.Listener.Addr().String()
	p := devSocks(t, 0, 4<<10, nil)
	if _, err := storVPNProbe(context.Background(), "socks5://"+p+"#x"); err == nil {
		t.Fatal("принял чужой ответ за Telegram")
	}
}

func devCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// Программа упала сразу после включения VPN — в следующий раз он сам не включается, но включается кнопкой.
func TestDevStorVPNAfterCrash(t *testing.T) {
	old := storVPNDC
	defer func() { storVPNDC = old }()
	storVPNDC = devDC(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "vpn.json"), []byte(`{"servers":[{"id":"a","name":"А","proto":"socks5","link":"socks5://`+devSocks(t, 0, 64<<10, nil)+`#x"}],"last":"a"}`), 0600)
	s := newStorTG(dir)
	ctx, cancel := context.WithCancel(context.Background())
	go s.vpn.run(ctx)
	devWait(t, "включение", func() bool { _, err := os.Stat(s.vpn.mark()); return err == nil && s.vpn.on() })
	cancel() // «авария»: метка осталась
	s = newStorTG(dir)
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	go s.vpn.run(ctx)
	time.Sleep(300 * time.Millisecond)
	if s.vpn.on() || !strings.Contains(s.VPNStatus(), "выключен") {
		t.Fatal(s.VPNStatus())
	}
	s.CheckVPN()
	devWait(t, "кнопка «Проверить»", func() bool { return strings.Contains(s.VPNStatus(), "работает") })
}

// Сбой внутри соединения становится ошибкой, а не аварией программы.
func TestDevStorVPNPanic(t *testing.T) {
	f := func() (err error) {
		defer storSafe(newStorTG(t.TempDir()), "проверка", &err)
		var v *storVPN
		v.file = "x"
		return nil
	}
	if f() == nil {
		t.Fatal("нет ошибки")
	}
}
