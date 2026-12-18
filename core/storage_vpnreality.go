//go:build dev

package main

// VLESS + REALITY (+ flow xtls-rprx-vision) — как в Xray / Happ.
//
// REALITY: обычное TLS 1.3 с «отпечатком» браузера (uTLS). В поле session_id ClientHello
// кладётся зашифрованная метка (shortId + время): ключ — общий секрет X25519 между ключом
// клиента из ClientHello и публичным ключом сервера (pbk). Свой сервер отвечает временным
// сертификатом, подписанным HMAC этим же ключом — так мы проверяем, что попали куда надо.
//
// Vision: первые пакеты внутри соединения идут в «рамках» с выравниванием (padding).

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	mrand "math/rand"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	utls "github.com/refraction-networking/utls"
	"golang.org/x/crypto/hkdf"
)

type realityOpts struct {
	sni     string
	fp      string
	pub     []byte
	shortID []byte
}

func utlsHello(fp string) utls.ClientHelloID {
	switch strings.ToLower(fp) {
	case "firefox":
		return utls.HelloFirefox_Auto
	case "safari":
		return utls.HelloSafari_Auto
	case "ios":
		return utls.HelloIOS_Auto
	case "edge":
		return utls.HelloEdge_Auto
	case "random", "randomized": // случайный из обычных браузеров (у «случайного» uTLS может не быть X25519)
		return []utls.ClientHelloID{utls.HelloChrome_Auto, utls.HelloFirefox_Auto, utls.HelloSafari_Auto, utls.HelloEdge_Auto}[mrand.Intn(4)]
	}
	return utls.HelloChrome_Auto
}

func b64key(s string) ([]byte, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "=")
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

// realitySpec — отпечаток браузера с ключом X25519MLKEM768 (как в Chrome 131+ / Firefox 132+).
// Новые серверы REALITY без него соединение не принимают; ключ ML-KEM должен идти раньше X25519.
func realitySpec(id utls.ClientHelloID) (utls.ClientHelloSpec, error) {
	spec, err := utls.UTLSIdToSpec(id)
	if err != nil {
		return spec, err
	}
	isPQ := func(g utls.CurveID) bool {
		return g == utls.X25519Kyber768Draft00 || g == utls.X25519Kyber768Draft00Old || g == utls.X25519Kyber512Draft00 || g == utls.P256Kyber768Draft00
	}
	for _, ext := range spec.Extensions {
		switch e := ext.(type) {
		case *utls.SupportedCurvesExtension:
			var out []utls.CurveID
			added := false
			for _, g := range e.Curves {
				if isPQ(g) || g == utls.X25519MLKEM768 {
					continue
				}
				if !added && g != utls.CurveID(utls.GREASE_PLACEHOLDER) {
					out = append(out, utls.X25519MLKEM768)
					added = true
				}
				out = append(out, g)
			}
			e.Curves = out
		case *utls.KeyShareExtension:
			var out []utls.KeyShare
			added := false
			for _, k := range e.KeyShares {
				if isPQ(k.Group) || k.Group == utls.X25519MLKEM768 {
					continue
				}
				if !added && k.Group != utls.CurveID(utls.GREASE_PLACEHOLDER) {
					out = append(out, utls.KeyShare{Group: utls.X25519MLKEM768})
					added = true
				}
				out = append(out, k)
			}
			e.KeyShares = out
		}
	}
	return spec, nil
}

// realityClient — рукопожатие REALITY поверх готового TCP-соединения.
func realityClient(ctx context.Context, c net.Conn, o realityOpts) (net.Conn, error) {
	var authKey []byte
	verified := false
	cfg := &utls.Config{
		ServerName:             o.sni,
		InsecureSkipVerify:     true,
		SessionTicketsDisabled: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("REALITY: нет сертификата")
			}
			cert, err := x509.ParseCertificate(raw[0])
			if err != nil {
				return err
			}
			if pub, ok := cert.PublicKey.(ed25519.PublicKey); ok && authKey != nil {
				h := hmac.New(sha512.New, authKey)
				h.Write(pub)
				if bytes.Equal(h.Sum(nil), cert.Signature) {
					verified = true
					return nil
				}
			}
			return errors.New("REALITY: сервер не подтвердил ключ (pbk/sid неверны или сервер чужой)")
		},
	}
	spec, err := realitySpec(utlsHello(o.fp))
	if err != nil {
		return nil, err
	}
	uc := utls.UClient(c, cfg, utls.HelloCustom)
	if err := uc.ApplyPreset(&spec); err != nil {
		return nil, err
	}
	if err := uc.BuildHandshakeState(); err != nil {
		return nil, err
	}
	hello := uc.HandshakeState.Hello
	if len(hello.Raw) < 39+32 || hello.Raw[38] != 32 {
		return nil, errors.New("REALITY: неожиданный ClientHello")
	}
	sid := make([]byte, 32)
	sid[0], sid[1], sid[2], sid[3] = 25, 1, 1, 0 // версия «клиента» и резерв
	binary.BigEndian.PutUint32(sid[4:], uint32(time.Now().Unix()))
	copy(sid[8:], o.shortID)
	srvPub, err := ecdh.X25519().NewPublicKey(o.pub)
	if err != nil {
		return nil, errors.New("REALITY: неверный публичный ключ (pbk)")
	}
	var ek *ecdh.PrivateKey
	if p := uc.HandshakeState.State13.KeySharesParams; p != nil {
		ek, _ = p.GetEcdheKey(utls.X25519)
	}
	if ek == nil {
		ek = uc.HandshakeState.State13.EcdheKey
	}
	if ek == nil || ek.Curve() != ecdh.X25519() {
		return nil, errors.New("REALITY: в ClientHello нет ключа X25519")
	}
	shared, err := ek.ECDH(srvPub)
	if err != nil {
		return nil, err
	}
	authKey = make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, shared, hello.Random[:20], []byte("REALITY")), authKey); err != nil {
		return nil, err
	}
	blk, _ := aes.NewCipher(authKey)
	gcm, _ := cipher.NewGCM(blk)
	copy(hello.Raw[39:], make([]byte, 32)) // session_id обнуляется на время шифрования
	sealed := gcm.Seal(nil, hello.Random[20:], sid[:16], hello.Raw)
	hello.SessionId = sealed
	copy(hello.Raw[39:], sealed)
	if err := uc.HandshakeContext(ctx); err != nil {
		return nil, fmt.Errorf("REALITY: %w", err)
	}
	if !verified {
		uc.Close()
		return nil, errors.New("REALITY: сервер не подтвердил ключ")
	}
	return uc, nil
}

// ---------- Дробление ClientHello (параметр fm из Happ) ----------

type fragOpts struct {
	minLen, maxLen     int
	minDelay, maxDelay int // мс
	maxSplit           int
}

func parseRange(s string) (int, int) {
	s = strings.TrimSpace(s)
	if a, b, ok := strings.Cut(s, "-"); ok {
		x, _ := strconv.Atoi(strings.TrimSpace(a))
		y, _ := strconv.Atoi(strings.TrimSpace(b))
		if y < x {
			y = x
		}
		return x, y
	}
	x, _ := strconv.Atoi(s)
	return x, x
}

// parseFragment — {"tcp":[{"type":"fragment","settings":{"length":"10-20","delay":"0","packets":"tlshello"}}]}
func parseFragment(fm string) *fragOpts {
	if fm == "" {
		return nil
	}
	var v struct {
		TCP []struct {
			Type     string `json:"type"`
			Settings struct {
				Length   string      `json:"length"`
				Delay    string      `json:"delay"`
				Packets  string      `json:"packets"`
				MaxSplit interface{} `json:"maxSplit"`
			} `json:"settings"`
		} `json:"tcp"`
	}
	if json.Unmarshal([]byte(fm), &v) != nil {
		return nil
	}
	for _, t := range v.TCP {
		if t.Type != "fragment" || (t.Settings.Packets != "" && t.Settings.Packets != "tlshello") {
			continue
		}
		f := &fragOpts{}
		f.minLen, f.maxLen = parseRange(t.Settings.Length)
		f.minDelay, f.maxDelay = parseRange(t.Settings.Delay)
		if s := fmt.Sprint(t.Settings.MaxSplit); s != "" && s != "<nil>" {
			_, f.maxSplit = parseRange(s)
		}
		if f.minLen <= 0 {
			f.minLen, f.maxLen = 10, 20
		}
		return f
	}
	return nil
}

func rnd(a, b int) int {
	if b <= a {
		return a
	}
	return a + mrand.Intn(b-a+1)
}

// fragConn — первая запись (TLS-запись с ClientHello) уходит несколькими маленькими TLS-записями.
type fragConn struct {
	net.Conn
	f    *fragOpts
	once sync.Once
}

func (c *fragConn) Write(p []byte) (int, error) {
	first := false
	c.once.Do(func() { first = true })
	if !first || len(p) < 6 || p[0] != 0x16 {
		return c.Conn.Write(p)
	}
	recLen := int(binary.BigEndian.Uint16(p[3:5]))
	if 5+recLen > len(p) {
		return c.Conn.Write(p)
	}
	body := p[5 : 5+recLen]
	pieces := 0
	for len(body) > 0 {
		n := rnd(c.f.minLen, c.f.maxLen)
		pieces++
		if n > len(body) || (c.f.maxSplit > 0 && pieces >= c.f.maxSplit) {
			n = len(body)
		}
		rec := make([]byte, 5+n)
		copy(rec, p[:3])
		binary.BigEndian.PutUint16(rec[3:], uint16(n))
		copy(rec[5:], body[:n])
		if _, err := c.Conn.Write(rec); err != nil {
			return 0, err
		}
		body = body[n:]
		if d := rnd(c.f.minDelay, c.f.maxDelay); d > 0 && len(body) > 0 {
			time.Sleep(time.Duration(d) * time.Millisecond)
		}
	}
	if rest := p[5+recLen:]; len(rest) > 0 {
		if _, err := c.Conn.Write(rest); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// ---------- Vision (flow xtls-rprx-vision) ----------

const (
	visionContinue = 0
	visionEnd      = 1
	visionDirect   = 2
)

// visionAddons — поле «addons» заголовка VLESS: protobuf { flow: "xtls-rprx-vision" }.
func visionAddons() []byte {
	f := "xtls-rprx-vision"
	return append([]byte{0x0a, byte(len(f))}, f...)
}

func visionPad(b []byte, cmd byte, uuid []byte, long bool) []byte {
	pad := mrand.Intn(256)
	if long && len(b) < 900 {
		pad = mrand.Intn(500) + 900 - len(b)
	}
	out := make([]byte, 0, len(uuid)+5+len(b)+pad)
	out = append(out, uuid...)
	out = append(out, cmd)
	out = binary.BigEndian.AppendUint16(out, uint16(len(b)))
	out = binary.BigEndian.AppendUint16(out, uint16(pad))
	out = append(out, b...)
	return append(out, make([]byte, pad)...)
}

// visionConn — VLESS c Vision. Заголовок VLESS и первая порция данных уходят вместе, в «рамке»
// с командой «конец выравнивания» (трафик Telegram — не TLS, дальше идёт как есть).
// Ответ сервера: 2 байта заголовка VLESS, затем рамки с UUID, пока не придёт «конец».
type visionConn struct {
	net.Conn
	uuid []byte

	wmu  sync.Mutex
	hdr  []byte // заголовок VLESS (ещё не отправлен)
	wraw bool

	rmu     sync.Mutex
	gotResp bool
	rraw    bool
	rfirst  bool // ждём UUID перед первой рамкой
	content int  // осталось данных в текущей рамке
	padding int  // осталось выравнивания в текущей рамке
	cmd     byte
	pend    []byte
}

func newVisionConn(c net.Conn, uuid, hdr []byte) *visionConn {
	return &visionConn{Conn: c, uuid: uuid, hdr: hdr, rfirst: true, content: -1}
}

func (c *visionConn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.wraw {
		return c.Conn.Write(p)
	}
	// Первая запись: заголовок VLESS + рамка(uuid, «конец», данные). Большие данные — частями.
	chunk := p
	if len(chunk) > 8192 {
		chunk = chunk[:8192]
	}
	out := append(append([]byte(nil), c.hdr...), visionPad(chunk, visionEnd, c.uuid, false)...)
	if _, err := c.Conn.Write(out); err != nil {
		return 0, err
	}
	c.hdr = nil
	c.wraw = true
	if rest := p[len(chunk):]; len(rest) > 0 {
		if _, err := c.Conn.Write(rest); err != nil {
			return len(chunk), err
		}
	}
	return len(p), nil
}

func (c *visionConn) readFull(b []byte) error {
	_, err := io.ReadFull(c.Conn, b)
	return err
}

func (c *visionConn) Read(p []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()
	if len(c.pend) > 0 {
		n := copy(p, c.pend)
		c.pend = c.pend[n:]
		return n, nil
	}
	if !c.gotResp {
		var h [2]byte
		if err := c.readFull(h[:]); err != nil {
			return 0, err
		}
		if h[1] > 0 {
			if _, err := io.CopyN(io.Discard, c.Conn, int64(h[1])); err != nil {
				return 0, err
			}
		}
		c.gotResp = true
	}
	for !c.rraw {
		if c.content > 0 {
			n := len(p)
			if n > c.content {
				n = c.content
			}
			n, err := c.Conn.Read(p[:n])
			c.content -= n
			return n, err
		}
		if c.padding > 0 {
			if _, err := io.CopyN(io.Discard, c.Conn, int64(c.padding)); err != nil {
				return 0, err
			}
			c.padding = 0
		}
		if c.content == 0 && (c.cmd == visionEnd || c.cmd == visionDirect) {
			c.rraw = true
			break
		}
		// новая рамка
		if c.rfirst {
			u := make([]byte, 16)
			if err := c.readFull(u); err != nil {
				return 0, err
			}
			if !bytes.Equal(u, c.uuid) {
				// сервер не прислал рамку — это уже обычные данные
				c.rraw, c.pend = true, u
				n := copy(p, c.pend)
				c.pend = c.pend[n:]
				return n, nil
			}
			c.rfirst = false
		}
		var h [5]byte
		if err := c.readFull(h[:]); err != nil {
			return 0, err
		}
		c.cmd = h[0]
		c.content = int(binary.BigEndian.Uint16(h[1:3]))
		c.padding = int(binary.BigEndian.Uint16(h[3:5]))
	}
	return c.Conn.Read(p)
}

// vlessHeader — заголовок запроса VLESS (команда TCP) к адресу.
func vlessHeader(uuid []byte, addons []byte, addr string) ([]byte, error) {
	h, ps, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, _ := strconv.Atoi(ps)
	b := append([]byte{0}, uuid...)
	b = append(b, byte(len(addons)))
	b = append(b, addons...)
	b = append(b, 1)
	b = binary.BigEndian.AppendUint16(b, uint16(port))
	if ip := net.ParseIP(h); ip != nil && ip.To4() != nil {
		b = append(append(b, 1), ip.To4()...)
	} else if ip != nil {
		b = append(append(b, 3), ip.To16()...)
	} else {
		b = append(append(b, 2, byte(len(h))), h...)
	}
	return b, nil
}

func parseShortID(s string) []byte {
	b, _ := hex.DecodeString(s)
	if len(b) > 8 {
		b = b[:8]
	}
	return b
}
