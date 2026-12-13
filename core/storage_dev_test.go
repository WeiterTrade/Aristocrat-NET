//go:build dev

package main

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

// Ссылки Хранилища на порту раздачи: GET /s/… и /d/… обслуживаются обычным HTTP с keep-alive.
func TestDevStorageServeWeb(t *testing.T) {
	eng := &Engine{Share: &ShareAuth{Web: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok:"+r.URL.Path)
	})}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				br := bufio.NewReader(c)
				if p, err := br.Peek(7); err == nil && (string(p) == "GET /s/" || string(p) == "GET /d/") {
					eng.serveWeb(c, br)
					return
				}
				c.Close()
			}(c)
		}
	}()
	cl := &http.Client{}
	for _, p := range []string{"/s/item", "/d/item/файл.jpg", "/s/item/2"} {
		resp, err := cl.Get("http://" + ln.Addr().String() + p)
		if err != nil {
			t.Fatal(p, err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !strings.HasPrefix(string(b), "ok:/") {
			t.Fatalf("%s: %q", p, b)
		}
	}
}

func TestDevStorageKind(t *testing.T) {
	for name, want := range map[string]string{"a.JPG": "image", "v.mkv": "video-other", "v.mp4": "video", "d.pdf": "pdf", "x.zip": "other"} {
		if got := storKind(name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}
