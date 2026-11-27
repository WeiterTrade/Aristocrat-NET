package main

import (
	"bufio"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// clientHello — настоящий ClientHello Go с указанным именем.
func clientHello(t *testing.T, name string) []byte {
	a, b := net.Pipe()
	got := make(chan []byte, 1)
	go func() {
		buf := make([]byte, 8192)
		n, _ := b.Read(buf)
		got <- buf[:n]
		b.Close()
	}()
	go tls.Client(a, &tls.Config{ServerName: name, InsecureSkipVerify: true}).Handshake()
	select {
	case h := <-got:
		a.Close()
		return h
	case <-time.After(3 * time.Second):
		t.Fatal("нет ClientHello")
		return nil
	}
}

func TestFirstName(t *testing.T) {
	if n := firstName(clientHello(t, "pagead2.googlesyndication.com")); n != "pagead2.googlesyndication.com" {
		t.Fatalf("SNI: %q", n)
	}
	if n := firstName([]byte("GET /x HTTP/1.1\r\nUser-Agent: a\r\nHost: Ads.Example.com:8080\r\n\r\n")); n != "ads.example.com" {
		t.Fatalf("Host: %q", n)
	}
	for _, junk := range [][]byte{nil, {0x16}, {0x16, 3, 1, 0, 5, 1, 0}, []byte("SSH-2.0-OpenSSH\r\n")} {
		if n := firstName(junk); n != "" {
			t.Fatalf("мусор дал имя %q", n)
		}
	}
}

// Браузер узнал адрес сам (шифрованный DNS) и подключается по IP: реклама всё равно блокируется по SNI.
func TestAdBlockBySNI(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "page") }))
	defer srv.Close()
	_, p, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "https://"))
	port, _ := strconv.Atoi(p)

	e := NewEngine(NewResolver("cloudflare", t.Logf), t.Logf)
	e.Ads = NewAdBlock(t.TempDir(), nil)
	e.Plain.Store(true)
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	pp := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if err := e.Start(pp); err != nil {
		t.Fatal(err)
	}
	defer e.Stop()

	get := func(sni string) error {
		c := socksConnect(t, pp, "127.0.0.1", port)
		defer c.Close()
		tc := tls.Client(c, &tls.Config{ServerName: sni, InsecureSkipVerify: true})
		_ = tc.SetDeadline(time.Now().Add(5 * time.Second))
		return tc.Handshake()
	}
	if err := get("pagead2.googlesyndication.com"); err == nil {
		t.Fatal("реклама по SNI не заблокирована")
	}
	if err := get("news.example.org"); err != nil {
		t.Fatalf("обычный сайт не открылся: %v", err)
	}
	if n := e.hostFor("127.0.0.1"); n != "127.0.0.1" {
		t.Fatalf("имя из соединения подменило адрес: %q", n)
	}

	// DNS по TCP на адрес DNS внутри VPN: отвечает само ядро (реклама — 0.0.0.0).
	c := socksConnect(t, pp, fakeDNS, 53)
	defer c.Close()
	q := []byte{0x12, 0x34, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, l := range strings.Split("doubleclick.net", ".") {
		q = append(append(q, byte(len(l))), l...)
	}
	q = append(q, 0, 0, 1, 0, 1)
	c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...))
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	br := bufio.NewReader(c)
	lb := make([]byte, 2)
	if _, err := io.ReadFull(br, lb); err != nil {
		t.Fatalf("DNS по TCP: %v", err)
	}
	resp := make([]byte, binary.BigEndian.Uint16(lb))
	if _, err := io.ReadFull(br, resp); err != nil || resp[0] != 0x12 || resp[1] != 0x34 {
		t.Fatalf("ответ DNS: %v %v", resp, err)
	}
	if !strings.HasSuffix(string(resp), string([]byte{0, 0, 0, 0})) {
		t.Fatalf("реклама в DNS не заблокирована: %v", resp)
	}
}
