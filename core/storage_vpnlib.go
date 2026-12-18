//go:build dev

package main

// Свой VPN для связи с Telegram: подписка (как в Happ / v2rayNG) или ссылки серверов.
// Поддерживаются: trojan://, vless:// (TLS или без, TCP или WebSocket), ss:// (Shadowsocks AEAD),
// tg://proxy и https://t.me/proxy (MTProxy), socks5://. Через выбранный сервер идёт только
// связь Хранилища с Telegram — остальной интернет на компьютере не трогается.

import (
	"bufio"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
	"golang.org/x/net/proxy"
	"nhooyr.io/websocket"
)

// VPNServer — сервер из подписки.
type VPNServer struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Proto string `json:"proto"`
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Link  string `json:"link"`
	Note  string `json:"note,omitempty"` // почему не поддерживается
}

// ---------- Подписка ----------

func b64any(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.NewReplacer("\r", "", "\n", "", " ", "").Replace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("не base64")
}

// parseVPNList — серверы из текста подписки или вставленных ссылок.
func parseVPNList(text string) []VPNServer {
	text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if !strings.Contains(text, "://") {
		if b, err := b64any(text); err == nil {
			text = string(b)
		}
	}
	var out []VPNServer
	seen := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "://") {
			continue
		}
		v, err := parseVPNLink(line)
		if err != nil {
			continue
		}
		if seen[v.ID] {
			continue
		}
		seen[v.ID] = true
		out = append(out, v)
	}
	return out
}

func vpnID(link string) string {
	h := sha256.Sum256([]byte(link))
	return hex.EncodeToString(h[:6])
}

func parseVPNLink(link string) (VPNServer, error) {
	v := VPNServer{Link: link, ID: vpnID(link)}
	i := strings.Index(link, "://")
	if i <= 0 {
		return v, errors.New("не ссылка")
	}
	scheme := strings.ToLower(link[:i])
	v.Proto = scheme
	if scheme == "vmess" {
		v.Proto, v.Note = "vmess", "VMess пока не поддерживается"
		if b, err := b64any(strings.TrimPrefix(link, "vmess://")); err == nil {
			s := string(b)
			v.Name = jsonField(s, "ps")
			v.Host = jsonField(s, "add")
			v.Port, _ = strconv.Atoi(jsonField(s, "port"))
		}
		if v.Name == "" {
			v.Name = "VMess"
		}
		return v, nil
	}
	if scheme == "ss" {
		return parseSS(link)
	}
	u, err := url.Parse(link)
	if err != nil {
		return v, err
	}
	v.Name, _ = url.PathUnescape(u.Fragment)
	v.Host = u.Hostname()
	v.Port, _ = strconv.Atoi(u.Port())
	q := u.Query()
	switch scheme {
	case "trojan":
	case "vless":
		if f := q.Get("flow"); f != "" && !strings.HasPrefix(f, "xtls-rprx-vision") {
			v.Note = "VLESS с flow " + f + " пока не поддерживается"
		}
		if strings.EqualFold(q.Get("security"), "reality") && q.Get("pbk") == "" {
			v.Note = "в ссылке REALITY нет ключа pbk"
		}
		if t := q.Get("type"); t != "" && t != "tcp" && t != "ws" && t != "raw" {
			v.Note = "VLESS через " + t + " пока не поддерживается"
		}
		if strings.EqualFold(q.Get("security"), "reality") && q.Get("type") == "ws" {
			v.Note = "REALITY через WebSocket не бывает — ссылка неверна"
		}
	case "socks5", "socks":
		v.Proto = "socks5"
	case "tg", "https":
		if scheme == "https" && !(u.Host == "t.me" && strings.HasPrefix(u.Path, "/proxy")) {
			return v, errors.New("не прокси")
		}
		v.Proto = "mtproxy"
		v.Host = q.Get("server")
		v.Port, _ = strconv.Atoi(q.Get("port"))
		if v.Name == "" {
			v.Name = "MTProxy " + v.Host
		}
	default:
		return v, errors.New("неизвестный протокол")
	}
	if v.Host == "" || v.Port == 0 {
		return v, errors.New("нет адреса")
	}
	if v.Name == "" {
		v.Name = v.Host
	}
	return v, nil
}

func jsonField(s, k string) string {
	i := strings.Index(s, `"`+k+`"`)
	if i < 0 {
		return ""
	}
	s = s[i+len(k)+2:]
	s = strings.TrimLeft(s, " :")
	if strings.HasPrefix(s, `"`) {
		if j := strings.Index(s[1:], `"`); j >= 0 {
			return s[1 : 1+j]
		}
		return ""
	}
	j := strings.IndexAny(s, ",}")
	if j < 0 {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(s[:j])
}

// ss://base64(method:password)@host:port#name  или  ss://base64(method:password@host:port)#name
func parseSS(link string) (VPNServer, error) {
	v := VPNServer{Link: link, ID: vpnID(link), Proto: "ss"}
	rest := strings.TrimPrefix(link, "ss://")
	if i := strings.Index(rest, "#"); i >= 0 {
		v.Name, _ = url.PathUnescape(rest[i+1:])
		rest = rest[:i]
	}
	if i := strings.Index(rest, "?"); i >= 0 {
		if strings.Contains(rest[i:], "plugin=") {
			v.Note = "Shadowsocks с плагином пока не поддерживается"
		}
		rest = rest[:i]
	}
	rest = strings.TrimSuffix(rest, "/")
	var userinfo, hostport string
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		userinfo, hostport = rest[:i], rest[i+1:]
		if b, err := b64any(userinfo); err == nil && strings.Contains(string(b), ":") {
			userinfo = string(b)
		} else if u, err := url.PathUnescape(userinfo); err == nil {
			userinfo = u
		}
	} else {
		b, err := b64any(rest)
		if err != nil {
			return v, err
		}
		s := string(b)
		j := strings.LastIndex(s, "@")
		if j < 0 {
			return v, errors.New("нет адреса")
		}
		userinfo, hostport = s[:j], s[j+1:]
	}
	h, p, err := net.SplitHostPort(hostport)
	if err != nil {
		return v, err
	}
	v.Host = h
	v.Port, _ = strconv.Atoi(p)
	method := strings.ToLower(strings.SplitN(userinfo, ":", 2)[0])
	if _, ok := ssCiphers[method]; !ok && v.Note == "" {
		v.Note = "шифр Shadowsocks " + method + " пока не поддерживается"
	}
	if v.Name == "" {
		v.Name = v.Host
	}
	return v, nil
}

// fetchVPNSub — загрузить подписку по ссылке. Серверы подписок (Remnawave, Marzban и др.)
// отвечают по-разному в зависимости от программы-клиента: пробуем представиться несколькими.
func fetchVPNSub(ctx context.Context, hc *http.Client, sub, hwid string) ([]VPNServer, error) {
	if _, err := url.ParseRequestURI(sub); err != nil {
		return nil, errors.New("неверная ссылка подписки")
	}
	var lastErr error
	for _, ua := range []string{"v2rayNG/1.10.5", "Happ/3.2.1", "Hiddify/2.5.7", "v2rayN/7.10", "clash-verge/v2.2.3"} {
		list, err := fetchVPNSubAs(ctx, hc, sub, ua, hwid)
		if err == nil && len(list) > 0 {
			return list, nil
		}
		if err != nil {
			log.Printf("vpn: подписка (%s): %v", ua, err)
			lastErr = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	if lastErr == nil {
		lastErr = errors.New("в подписке не нашлось серверов")
	}
	return nil, lastErr
}

func fetchVPNSubAs(ctx context.Context, hc *http.Client, sub, ua, hwid string) ([]VPNServer, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", sub, nil)
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	if hwid != "" { // как Happ / v2rayNG: некоторые сервисы без этого не отдают подписку
		req.Header.Set("X-HWID", hwid)
		req.Header.Set("X-Device-OS", vpnDeviceOS())
		req.Header.Set("X-Ver-OS", "10")
		req.Header.Set("X-Device-Model", "Hranilishche")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, errors.New("не удалось загрузить подписку: " + shortNetErr(err))
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != 200 {
		msg := strings.TrimSpace(string(b))
		if len(msg) > 120 || strings.Contains(msg, "<") {
			msg = ""
		}
		if msg != "" {
			return nil, fmt.Errorf("сервер подписки ответил %d: %s", resp.StatusCode, msg)
		}
		return nil, fmt.Errorf("сервер подписки ответил %d", resp.StatusCode)
	}
	text := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	low := strings.ToLower(text)
	switch {
	case strings.HasPrefix(low, "<!doctype") || strings.HasPrefix(low, "<html"):
		return nil, errors.New("по ссылке открывается веб-страница, а не подписка")
	case strings.HasPrefix(text, "{") || strings.HasPrefix(text, "["):
		if list := parseXrayJSON(text); len(list) > 0 {
			return list, nil
		}
		return nil, errors.New("подписка в формате JSON без поддерживаемых серверов")
	}
	list := parseVPNList(text)
	if len(list) == 0 && (strings.Contains(low, "happ://crypt") || strings.Contains(low, "happ://")) {
		return nil, errors.New("подписка зашифрована для приложения Happ — её может прочитать только Happ")
	}
	if len(list) == 0 {
		return nil, errors.New("в подписке не нашлось серверов")
	}
	return list, nil
}

func vpnDeviceOS() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows"
	case "android":
		return "Android"
	}
	return "Linux"
}

// parseXrayJSON — подписка в виде готовых настроек Xray (массив или один объект):
// берём outbounds и собираем из них ссылки.
func parseXrayJSON(text string) []VPNServer {
	var arr []map[string]interface{}
	if strings.HasPrefix(text, "[") {
		if json.Unmarshal([]byte(text), &arr) != nil {
			return nil
		}
	} else {
		var one map[string]interface{}
		if json.Unmarshal([]byte(text), &one) != nil {
			return nil
		}
		arr = []map[string]interface{}{one}
	}
	str := func(m map[string]interface{}, k string) string {
		if v, ok := m[k]; ok && v != nil {
			switch x := v.(type) {
			case string:
				return x
			case float64:
				return strconv.FormatInt(int64(x), 10)
			}
		}
		return ""
	}
	obj := func(m map[string]interface{}, k string) map[string]interface{} {
		x, _ := m[k].(map[string]interface{})
		if x == nil {
			x = map[string]interface{}{}
		}
		return x
	}
	first := func(m map[string]interface{}, k string) map[string]interface{} {
		if a, ok := m[k].([]interface{}); ok && len(a) > 0 {
			x, _ := a[0].(map[string]interface{})
			if x != nil {
				return x
			}
		}
		return map[string]interface{}{}
	}
	var out []VPNServer
	seen := map[string]bool{}
	for _, cfg := range arr {
		remark := str(cfg, "remarks")
		outs, _ := cfg["outbounds"].([]interface{})
		for _, o := range outs {
			ob, _ := o.(map[string]interface{})
			if ob == nil {
				continue
			}
			proto := str(ob, "protocol")
			set := obj(ob, "settings")
			ss := obj(ob, "streamSettings")
			q := url.Values{}
			netw := str(ss, "network")
			if netw == "" {
				netw = "tcp"
			}
			q.Set("type", netw)
			sec := str(ss, "security")
			if sec == "" {
				sec = "none"
			}
			q.Set("security", sec)
			if r := obj(ss, "realitySettings"); len(r) > 0 {
				q.Set("sni", str(r, "serverName"))
				q.Set("pbk", str(r, "publicKey"))
				q.Set("sid", str(r, "shortId"))
				q.Set("fp", str(r, "fingerprint"))
			}
			if t := obj(ss, "tlsSettings"); len(t) > 0 {
				q.Set("sni", str(t, "serverName"))
				q.Set("fp", str(t, "fingerprint"))
			}
			if w := obj(ss, "wsSettings"); len(w) > 0 {
				q.Set("path", str(w, "path"))
				q.Set("host", str(obj(w, "headers"), "Host"))
			}
			var link string
			switch proto {
			case "vless":
				vn := first(set, "vnext")
				u := first(vn, "users")
				q.Set("encryption", "none")
				if f := str(u, "flow"); f != "" {
					q.Set("flow", f)
				}
				link = "vless://" + str(u, "id") + "@" + net.JoinHostPort(str(vn, "address"), str(vn, "port")) + "?" + q.Encode()
			case "trojan":
				sv := first(set, "servers")
				link = "trojan://" + url.PathEscape(str(sv, "password")) + "@" + net.JoinHostPort(str(sv, "address"), str(sv, "port")) + "?" + q.Encode()
			case "shadowsocks":
				sv := first(set, "servers")
				ui := base64.RawURLEncoding.EncodeToString([]byte(str(sv, "method") + ":" + str(sv, "password")))
				link = "ss://" + ui + "@" + net.JoinHostPort(str(sv, "address"), str(sv, "port"))
			default:
				continue
			}
			name := remark
			if name == "" {
				name = str(ob, "tag")
			}
			link += "#" + url.PathEscape(name)
			v, err := parseVPNLink(link)
			if err != nil || seen[v.ID] {
				continue
			}
			seen[v.ID] = true
			out = append(out, v)
			break // в одной конфигурации берём первый сервер
		}
	}
	return out
}

// ---------- Подключение через сервер ----------

type dialFunc = func(ctx context.Context, network, addr string) (net.Conn, error)

// vpnDialer — как открыть соединение с адресом через сервер из ссылки.
func vpnDialer(link string) (dialFunc, error) {
	v, err := parseVPNLink(link)
	if err != nil {
		return nil, err
	}
	if v.Note != "" {
		return nil, errors.New(v.Note)
	}
	switch v.Proto {
	case "trojan", "vless":
		return streamDialer(v)
	case "ss":
		return ssDialer(v)
	case "socks5":
		d, err := proxyDialer(strings.Replace(link, "socks://", "socks5://", 1))
		if err != nil {
			return nil, err
		}
		return d.DialContext, nil
	}
	return nil, errors.New("этот тип сервера не подходит")
}

// socksAddr — адрес назначения в формате SOCKS (для trojan и shadowsocks).
func socksAddr(addr string) ([]byte, error) {
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, _ := strconv.Atoi(p)
	var b []byte
	if ip := net.ParseIP(h); ip != nil && ip.To4() != nil {
		b = append([]byte{1}, ip.To4()...)
	} else if ip != nil {
		b = append([]byte{4}, ip.To16()...)
	} else {
		b = append([]byte{3, byte(len(h))}, h...)
	}
	return binary.BigEndian.AppendUint16(b, uint16(port)), nil
}

func streamDialer(v VPNServer) (dialFunc, error) {
	u, err := url.Parse(v.Link)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	secure := v.Proto == "trojan" || strings.EqualFold(q.Get("security"), "tls")
	if strings.EqualFold(q.Get("security"), "none") {
		secure = false
	}
	sni := q.Get("sni")
	if sni == "" {
		sni = q.Get("peer")
	}
	if sni == "" {
		sni = v.Host
	}
	insecure := q.Get("allowInsecure") == "1" || q.Get("allowInsecure") == "true" || q.Get("insecure") == "1"
	var alpn []string
	if a := q.Get("alpn"); a != "" {
		alpn = strings.Split(a, ",")
	}
	ws := q.Get("type") == "ws"
	reality := strings.EqualFold(q.Get("security"), "reality")
	vision := v.Proto == "vless" && strings.HasPrefix(q.Get("flow"), "xtls-rprx-vision")
	frag := parseFragment(q.Get("fm"))
	var ropt realityOpts
	if reality {
		secure = false
		pub, err := b64key(q.Get("pbk"))
		if err != nil || len(pub) != 32 {
			return nil, errors.New("REALITY: неверный ключ pbk в ссылке")
		}
		ropt = realityOpts{sni: sni, fp: q.Get("fp"), pub: pub, shortID: parseShortID(q.Get("sid"))}
	}
	wsPath := q.Get("path")
	if wsPath == "" {
		wsPath = "/"
	}
	wsHost := q.Get("host")
	if wsHost == "" {
		wsHost = sni
	}
	server := net.JoinHostPort(v.Host, strconv.Itoa(v.Port))
	tcfg := &tls.Config{ServerName: sni, InsecureSkipVerify: insecure, NextProtos: alpn}

	// заголовок протокола
	header := func(addr string) ([]byte, error) {
		if v.Proto == "trojan" {
			pass, _ := url.PathUnescape(u.User.Username())
			sum := sha256.Sum224([]byte(pass))
			a, err := socksAddr(addr)
			if err != nil {
				return nil, err
			}
			b := []byte(hex.EncodeToString(sum[:]) + "\r\n")
			b = append(b, 1)
			b = append(b, a...)
			return append(b, '\r', '\n'), nil
		}
		id, err := parseUUID(u.User.Username())
		if err != nil {
			return nil, errors.New("неверный UUID в ссылке VLESS")
		}
		if vision {
			return vlessHeader(id, visionAddons(), addr)
		}
		h, p, _ := net.SplitHostPort(addr)
		port, _ := strconv.Atoi(p)
		b := append([]byte{0}, id...)
		b = append(b, 0, 1) // без дополнений, команда TCP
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

	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		hdr, err := header(addr)
		if err != nil {
			return nil, err
		}
		var c net.Conn
		if ws {
			scheme := "ws"
			if secure {
				scheme = "wss"
			}
			tr := &http.Transport{
				DialContext: func(ctx context.Context, n, a string) (net.Conn, error) {
					return (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", server)
				},
				TLSClientConfig: tcfg,
			}
			wc, resp, err := websocket.Dial(ctx, scheme+"://"+wsHost+wsPath, &websocket.DialOptions{HTTPClient: &http.Client{Transport: tr}, Host: wsHost})
			if resp != nil && resp.Body != nil {
				resp.Body.Close()
			}
			if err != nil {
				return nil, err
			}
			wc.SetReadLimit(1 << 30)
			c = websocket.NetConn(context.Background(), wc, websocket.MessageBinary)
		} else {
			raw, err := (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", server)
			if err != nil {
				return nil, err
			}
			c = raw
			if frag != nil {
				c = &fragConn{Conn: raw, f: frag}
			}
			if reality {
				rc, err := realityClient(ctx, c, ropt)
				if err != nil {
					raw.Close()
					return nil, err
				}
				c = rc
			} else if secure {
				tc := tls.Client(c, tcfg)
				if err := tc.HandshakeContext(ctx); err != nil {
					raw.Close()
					return nil, fmt.Errorf("TLS: %w", err)
				}
				c = tc
			}
		}
		if vision {
			id, _ := parseUUID(u.User.Username())
			return newVisionConn(c, id, hdr), nil
		}
		if v.Proto == "vless" {
			return &vlessConn{Conn: c, hdr: hdr}, nil
		}
		return &vpnPrefixConn{Conn: c, pre: hdr}, nil
	}, nil
}

func parseUUID(s string) ([]byte, error) {
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil || len(b) != 16 {
		return nil, errors.New("bad uuid")
	}
	return b, nil
}

// vpnPrefixConn — заголовок уходит вместе с первыми данными (как делают клиенты trojan).
type vpnPrefixConn struct {
	net.Conn
	mu  sync.Mutex
	pre []byte
}

func (c *vpnPrefixConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	pre := c.pre
	c.pre = nil
	c.mu.Unlock()
	if pre != nil {
		if _, err := c.Conn.Write(append(pre, p...)); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	return c.Conn.Write(p)
}

// vlessConn — заголовок VLESS при первой записи, ответ сервера (2+ байта) пропускается при первом чтении.
type vlessConn struct {
	net.Conn
	mu      sync.Mutex
	hdr     []byte
	rmu     sync.Mutex
	gotResp bool
}

func (c *vlessConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	h := c.hdr
	c.hdr = nil
	c.mu.Unlock()
	if h != nil {
		if _, err := c.Conn.Write(append(h, p...)); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	return c.Conn.Write(p)
}

func (c *vlessConn) Read(p []byte) (int, error) {
	c.rmu.Lock()
	if !c.gotResp {
		var h [2]byte
		if _, err := io.ReadFull(c.Conn, h[:]); err != nil {
			c.rmu.Unlock()
			return 0, err
		}
		if h[1] > 0 {
			if _, err := io.CopyN(io.Discard, c.Conn, int64(h[1])); err != nil {
				c.rmu.Unlock()
				return 0, err
			}
		}
		c.gotResp = true
	}
	c.rmu.Unlock()
	return c.Conn.Read(p)
}

// ---------- Shadowsocks (AEAD) ----------

var ssCiphers = map[string]int{"chacha20-ietf-poly1305": 32, "aes-256-gcm": 32, "aes-128-gcm": 16, "chacha20-poly1305": 32}

func ssAEAD(method string, key []byte) (cipher.AEAD, error) {
	if strings.HasPrefix(method, "chacha20") {
		return chacha20poly1305.New(key)
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func evpBytesToKey(pass string, n int) []byte {
	var out, prev []byte
	for len(out) < n {
		h := md5.New()
		h.Write(prev)
		h.Write([]byte(pass))
		prev = h.Sum(nil)
		out = append(out, prev...)
	}
	return out[:n]
}

func ssDialer(v VPNServer) (dialFunc, error) {
	rest := strings.TrimPrefix(v.Link, "ss://")
	if i := strings.IndexAny(rest, "#?"); i >= 0 {
		rest = rest[:i]
	}
	var userinfo string
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		userinfo = rest[:i]
		if b, err := b64any(userinfo); err == nil && strings.Contains(string(b), ":") {
			userinfo = string(b)
		} else if u, err := url.PathUnescape(userinfo); err == nil {
			userinfo = u
		}
	} else if b, err := b64any(rest); err == nil {
		s := string(b)
		userinfo = s[:strings.LastIndex(s, "@")]
	}
	mp := strings.SplitN(userinfo, ":", 2)
	if len(mp) != 2 {
		return nil, errors.New("неверная ссылка Shadowsocks")
	}
	method := strings.ToLower(mp[0])
	klen, ok := ssCiphers[method]
	if !ok {
		return nil, errors.New("шифр " + method + " не поддерживается")
	}
	key := evpBytesToKey(mp[1], klen)
	server := net.JoinHostPort(v.Host, strconv.Itoa(v.Port))
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		target, err := socksAddr(addr)
		if err != nil {
			return nil, err
		}
		raw, err := (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", server)
		if err != nil {
			return nil, err
		}
		return &ssConn{Conn: raw, method: method, key: key, pending: target}, nil
	}, nil
}

type ssConn struct {
	net.Conn
	method string
	key    []byte

	wmu     sync.Mutex
	w       cipher.AEAD
	wnonce  []byte
	pending []byte

	rmu    sync.Mutex
	r      cipher.AEAD
	rnonce []byte
	rbuf   []byte
}

func ssSubkey(key, salt []byte) []byte {
	sub := make([]byte, len(key))
	io.ReadFull(hkdf.New(sha1.New, key, salt, []byte("ss-subkey")), sub)
	return sub
}

func incNonce(n []byte) {
	for i := range n {
		n[i]++
		if n[i] != 0 {
			return
		}
	}
}

func (c *ssConn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	var out []byte
	if c.w == nil {
		salt := randBytes(len(c.key))
		a, err := ssAEAD(c.method, ssSubkey(c.key, salt))
		if err != nil {
			return 0, err
		}
		c.w, c.wnonce = a, make([]byte, a.NonceSize())
		out = append(out, salt...)
	}
	data := p
	if c.pending != nil {
		data = append(c.pending, p...)
		c.pending = nil
	}
	for len(data) > 0 {
		n := len(data)
		if n > 0x3fff {
			n = 0x3fff
		}
		var l [2]byte
		binary.BigEndian.PutUint16(l[:], uint16(n))
		out = c.w.Seal(out, c.wnonce, l[:], nil)
		incNonce(c.wnonce)
		out = c.w.Seal(out, c.wnonce, data[:n], nil)
		incNonce(c.wnonce)
		data = data[n:]
	}
	if _, err := c.Conn.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *ssConn) Read(p []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()
	if len(c.rbuf) > 0 {
		n := copy(p, c.rbuf)
		c.rbuf = c.rbuf[n:]
		return n, nil
	}
	if c.r == nil {
		salt := make([]byte, len(c.key))
		if _, err := io.ReadFull(c.Conn, salt); err != nil {
			return 0, err
		}
		a, err := ssAEAD(c.method, ssSubkey(c.key, salt))
		if err != nil {
			return 0, err
		}
		c.r, c.rnonce = a, make([]byte, a.NonceSize())
	}
	ov := c.r.Overhead()
	lb := make([]byte, 2+ov)
	if _, err := io.ReadFull(c.Conn, lb); err != nil {
		return 0, err
	}
	l, err := c.r.Open(lb[:0], c.rnonce, lb, nil)
	if err != nil {
		return 0, errors.New("shadowsocks: неверный пароль")
	}
	incNonce(c.rnonce)
	n := int(binary.BigEndian.Uint16(l)) & 0x3fff
	body := make([]byte, n+ov)
	if _, err := io.ReadFull(c.Conn, body); err != nil {
		return 0, err
	}
	pl, err := c.r.Open(body[:0], c.rnonce, body, nil)
	if err != nil {
		return 0, errors.New("shadowsocks: повреждённые данные")
	}
	incNonce(c.rnonce)
	k := copy(p, pl)
	c.rbuf = append(c.rbuf[:0], pl[k:]...)
	return k, nil
}

// mtproxyOf — адрес и секрет MTProxy из ссылки (nil — это не MTProxy).
func mtproxyOf(link string) (string, []byte, bool) {
	if link == "" {
		return "", nil, false
	}
	v, err := parseVPNLink(link)
	if err != nil || v.Proto != "mtproxy" {
		return "", nil, false
	}
	u, _ := url.Parse(link)
	sec := u.Query().Get("secret")
	b, err := hex.DecodeString(sec)
	if err != nil {
		if b, err = b64any(sec); err != nil {
			return "", nil, false
		}
	}
	return net.JoinHostPort(v.Host, strconv.Itoa(v.Port)), b, true
}

// vpnPing — время соединения с сервером (мс; -1 — недоступен).
func vpnPing(ctx context.Context, v VPNServer) int {
	t := time.Now()
	c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(v.Host, strconv.Itoa(v.Port)))
	if err != nil {
		return -1
	}
	c.Close()
	return int(time.Since(t).Milliseconds())
}

func shortNetErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i > 0 {
		s = s[i+2:]
	}
	return s
}

// proxyDialer — обычный прокси socks5.
func proxyDialer(raw string) (proxy.ContextDialer, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	d, err := proxy.FromURL(u, &net.Dialer{Timeout: 20 * time.Second})
	if err != nil {
		return nil, err
	}
	cd, ok := d.(proxy.ContextDialer)
	if !ok {
		return nil, errors.New("прокси не поддерживается")
	}
	return cd, nil
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}
