package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestJournalLines(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, strings.Repeat("x", 5000)) }))
	defer site.Close()
	_, p, _ := net.SplitHostPort(strings.TrimPrefix(site.URL, "http://"))
	port, _ := strconv.Atoi(p)

	jr := newJournal(t.TempDir())
	var on atomic.Bool
	e := NewEngine(NewResolver("cloudflare", t.Logf), t.Logf)
	e.Ads = NewAdBlock(t.TempDir(), nil)
	e.Plain.Store(true)
	e.Journal, e.JournalOn = jr.add, &on
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	pp := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if err := e.Start(pp); err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	fetch := func() {
		c := socksConnect(t, pp, "127.0.0.1", port)
		io.WriteString(c, "GET / HTTP/1.0\r\nHost: x\r\n\r\n")
		io.ReadAll(c)
		c.Close()
	}
	fetch() // выключен — строк нет
	on.Store(true)
	fetch()
	// реклама
	c, _ := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(pp))
	c.Write([]byte{5, 1, 0})
	io.ReadFull(c, make([]byte, 2))
	h := "doubleclick.net"
	c.Write(append(append([]byte{5, 1, 0, 3, byte(len(h))}, h...), 0, 80))
	io.ReadFull(c, make([]byte, 10))
	c.Close()
	time.Sleep(200 * time.Millisecond)

	text := jr.text()
	lines := strings.Count(text, "127.0.0.1:"+p)
	if lines != 1 {
		t.Fatalf("строк о сайте: %d (нужна 1 — журнал был выключен для первого запроса)\n%s", lines, text)
	}
	if !strings.Contains(text, "127.0.0.1:"+p+" · напрямую ·") || !strings.Contains(text, "· ок") || !strings.Contains(text, "↓4 КБ") && !strings.Contains(text, "↓5 КБ") {
		t.Fatalf("строка о соединении:\n%s", text)
	}
	if !strings.Contains(text, "doubleclick.net:80") || !strings.Contains(text, "реклама") {
		t.Fatalf("нет строки о рекламе:\n%s", text)
	}
}

func TestJournalReportAndSave(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	a := &App{dir: dir}
	a.s = defaultSettings()
	a.jr = newJournal(dir)
	a.res = NewResolver("cloudflare", t.Logf)
	a.eng = NewEngine(a.res, t.Logf)
	a.logf("проверка %d", 1)
	p, err := a.saveJournal()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := readFileT(p)
	if !strings.Contains(b, "Журнал Aristocrat NET") || !strings.Contains(b, "проверка 1") {
		t.Fatalf("отчёт:\n%s", b)
	}
}

func readFileT(p string) (string, error) {
	b, err := os.ReadFile(p)
	return string(b), err
}

func TestJournalRunningLine(t *testing.T) {
	jc := &jConn{start: time.Now().Add(-25 * time.Second)}
	jc.note.host, jc.note.port, jc.note.via = "video.example", 443, StratDev
	jc.out.Store(3 << 20)
	if l := jc.line("", "ещё идёт"); !strings.Contains(l, "video.example:443 · сервер") || !strings.Contains(l, "↓3.0 МБ") || !strings.HasSuffix(l, "ещё идёт") {
		t.Fatalf("строка: %s", l)
	}
}
