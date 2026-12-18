//go:build dev

package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/hkdf"
)

type devPeek struct {
	net.Conn
	r io.Reader
}

func (c *devPeek) Read(p []byte) (int, error) { return c.r.Read(p) }

// devReality — настоящий по протоколу сервер VLESS + REALITY + Vision для проверки.
func devReality(t *testing.T, skip *atomic.Bool) string {
	priv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	pub, sk, _ := ed25519.GenerateKey(rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "x"}, NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, pub, sk)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	one := func(raw net.Conn) {
		defer raw.Close()
		var seen, b []byte // ClientHello может прийти несколькими записями
		for len(b) < 4 || len(b) < 4+(int(b[1])<<16|int(b[2])<<8|int(b[3])) {
			h := make([]byte, 5)
			if _, err := io.ReadFull(raw, h); err != nil {
				return
			}
			r := make([]byte, binary.BigEndian.Uint16(h[3:]))
			if _, err := io.ReadFull(raw, r); err != nil {
				return
			}
			seen, b = append(append(seen, h...), r...), append(b, r...)
		}
		random := b[6:38]
		p := b[38:]
		p = p[1+int(p[0]):]
		p = p[2+int(binary.BigEndian.Uint16(p)):]
		p = p[1+int(p[0]):]
		p = p[2:]
		var share []byte
		for len(p) >= 4 {
			id, n := binary.BigEndian.Uint16(p), int(binary.BigEndian.Uint16(p[2:]))
			e := p[4 : 4+n]
			p = p[4+n:]
			if id != 51 {
				continue
			}
			for e = e[2:]; len(e) >= 4; {
				g, k := binary.BigEndian.Uint16(e), int(binary.BigEndian.Uint16(e[2:]))
				if g == 29 {
					share = e[4 : 4+k]
				}
				e = e[4+k:]
			}
		}
		cp, err := ecdh.X25519().NewPublicKey(share)
		if err != nil {
			t.Error("нет ключа X25519", err)
			return
		}
		sec, _ := priv.ECDH(cp)
		key := make([]byte, 32)
		io.ReadFull(hkdf.New(sha256.New, sec, random[:20], []byte("REALITY")), key)
		m := hmac.New(sha512.New, key)
		m.Write(pub)
		c2 := append([]byte(nil), der...)
		copy(c2[len(c2)-64:], m.Sum(nil))
		s := tls.Server(&devPeek{raw, io.MultiReader(bytes.NewReader(seen), raw)}, &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{c2}, PrivateKey: sk}}})
		if err := s.Handshake(); err != nil {
			skip.Store(strings.Contains(err.Error(), "signature algorithms"))
			return
		}
		// VLESS: версия, uuid, дополнения, команда, порт, адрес
		hd := make([]byte, 18)
		io.ReadFull(s, hd)
		io.ReadFull(s, make([]byte, hd[17]))
		a := make([]byte, 4)
		io.ReadFull(s, a)
		var host string
		if a[3] == 1 {
			ip := make([]byte, 4)
			io.ReadFull(s, ip)
			host = net.IP(ip).String()
		} else {
			n := make([]byte, 1)
			io.ReadFull(s, n)
			d := make([]byte, n[0])
			io.ReadFull(s, d)
			host = string(d)
		}
		f := make([]byte, 21)
		io.ReadFull(s, f)
		d := make([]byte, int(binary.BigEndian.Uint16(f[17:]))+int(binary.BigEndian.Uint16(f[19:])))
		io.ReadFull(s, d)
		o, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(a[1:])))))
		if err != nil {
			return
		}
		defer o.Close()
		o.Write(d[:binary.BigEndian.Uint16(f[17:])])
		go func() { io.Copy(o, s); o.Close() }()
		buf := make([]byte, 8000)
		for i := 0; ; i++ {
			n, err := o.Read(buf)
			if n > 0 {
				out := buf[:n]
				if i < 4 {
					cmd := byte(visionContinue)
					if i == 3 {
						cmd = visionEnd
					}
					var id []byte
					if i == 0 {
						s.Write([]byte{0, 0})
						id = hd[1:17]
					}
					out = visionPad(out, cmd, id, true)
				}
				if _, e := s.Write(out); e != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go one(c)
		}
	}()
	return fmt.Sprintf("vless://a1a564e9-ca86-4947-be05-13ec0ca3b58e@%s?encryption=none&flow=xtls-rprx-vision&type=tcp&security=reality&sni=example.com&pbk=%s&sid=8718c58d3d51db59&fm=%%7B%%22tcp%%22%%3A%%5B%%7B%%22type%%22%%3A%%22fragment%%22%%2C%%22settings%%22%%3A%%7B%%22length%%22%%3A%%2210-20%%22%%2C%%22delay%%22%%3A%%220%%22%%2C%%22packets%%22%%3A%%22tlshello%%22%%7D%%7D%%5D%%7D", l.Addr(), base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()))
}

// Подписка из серверов REALITY + Vision (такая и у пользователя): проверка, замер скорости, соединение бота.
func TestDevStorVPNReality(t *testing.T) {
	oldDC, oldURL := storVPNDC, storVPNSpeedURLs
	defer func() { storVPNDC, storVPNSpeedURLs = oldDC, oldURL }()
	storVPNDC = devDC(t)
	var skip atomic.Bool
	link := devReality(t, &skip)
	var l []VPNServer
	for i, fp := range []string{"chrome", "firefox", "edge", "safari", "ios", "android", "random", "", "chrome", "firefox", "qq", "randomized", "safari", "edge"} {
		l = append(l, VPNServer{ID: strconv.Itoa(i), Name: "🇳🇱 NL-" + strconv.Itoa(i), Link: link + "&fp=" + fp + "#x"})
	}
	big := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, 8<<20)) })
	for _, srv := range []*httptest.Server{httptest.NewServer(big), httptest.NewTLSServer(big)} {
		storVPNSpeedURLs = []string{srv.URL}
		best, info, why := storVPNPick(devCtx(t), l, nil)
		srv.Close()
		if skip.Load() {
			t.Skip("стандартный сервер Go не отвечает подписью REALITY (полная проверка — с исправленным crypto/tls)")
		}
		if best == nil || !strings.Contains(info, "14 из 14") {
			t.Fatal(info, why)
		}
		t.Log(best.Name, info)
	}
}
