package main

// Вход в раздачу «Ебаная Чукотка» по протоколу Trojan — для сторонних приложений вроде Happ
// (на iPhone нашего приложения нет). Trojan — это TLS (он уже есть на порту раздачи) и в начале
// соединения: hex(SHA224(пароль)) CRLF, команда, адрес, порт CRLF — дальше сами данные.
// Пароль — отдельный «ключ для Happ», его можно сменить, не трогая код подключения приложений.

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// trojanHead — начало соединения похоже на Trojan (56 шестнадцатеричных знаков и CRLF).
func trojanHead(br *bufio.Reader) (string, bool) {
	b, err := br.Peek(58)
	if err != nil || b[56] != '\r' || b[57] != '\n' {
		return "", false
	}
	for _, ch := range b[:56] {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f') {
			return "", false
		}
	}
	return string(b[:56]), true
}

func (e *Engine) handleTrojan(c net.Conn, br *bufio.Reader, hash string) {
	var cl *ShareClient
	if e.Share.Trojan != nil {
		cl = e.Share.Trojan(hash)
	}
	if cl == nil {
		return // чужой — молча закрываем, как обычный сервер
	}
	_, _ = br.Discard(58)
	hdr := make([]byte, 2) // команда и тип адреса
	if _, err := io.ReadFull(br, hdr); err != nil {
		return
	}
	host, port, err := readSocksAddr(br, hdr[1])
	if err != nil {
		return
	}
	if _, err := io.ReadFull(br, make([]byte, 2)); err != nil { // CRLF
		return
	}
	if cc, ok := c.(*countConn); ok {
		cc.owner.Store(cl)
	}
	cl.Active.Add(1)
	defer cl.Active.Add(-1)
	_ = c.SetDeadline(time.Time{})
	switch hdr[0] {
	case 1: // CONNECT
	case 3: // UDP (DNS, звонки)
		e.trojanUDP(c, br)
		return
	default:
		return
	}
	// Как у приложения: через компьютер-выход, если он подключён, иначе — сам сервер.
	if e.Share.Exit != nil && !e.Ads.Blocked(host) {
		if up, err := e.Share.Exit(host, port); err == nil {
			note(c, func(n *connNote) { n.host, n.port, n.via = host, port, "exit" })
			e.relay(c, br, host, port, nil, up, StratDev)
			return
		}
	}
	up, via, err := e.connect(host, port)
	noteConnect(c, host, port, via, err)
	if err != nil {
		return
	}
	e.relay(c, br, host, port, nil, up, via)
}

// trojanUDP — пакеты UDP внутри соединения Trojan: адрес, порт, длина, CRLF, данные.
// Уходят в интернет с самого сервера (DNS и звонки; QUIC не пропускаем — браузеры перейдут на TCP).
func (e *Engine) trojanUDP(c net.Conn, br *bufio.Reader) {
	pc, err := net.ListenUDP("udp", nil)
	if err != nil {
		return
	}
	defer pc.Close()
	go func() {
		buf := make([]byte, 64*1024)
		for {
			_ = pc.SetReadDeadline(time.Now().Add(2 * time.Minute))
			n, from, err := pc.ReadFromUDP(buf)
			if err != nil {
				c.Close()
				return
			}
			var f []byte
			if ip4 := from.IP.To4(); ip4 != nil {
				f = append([]byte{1}, ip4...)
			} else {
				f = append([]byte{4}, from.IP.To16()...)
			}
			f = binary.BigEndian.AppendUint16(f, uint16(from.Port))
			f = binary.BigEndian.AppendUint16(f, uint16(n))
			f = append(append(f, '\r', '\n'), buf[:n]...)
			if _, err := c.Write(f); err != nil {
				return
			}
		}
	}()
	for {
		at := make([]byte, 1)
		if _, err := io.ReadFull(br, at); err != nil {
			return
		}
		host, port, err := readSocksAddr(br, at[0])
		if err != nil {
			return
		}
		lb := make([]byte, 4) // длина и CRLF
		if _, err := io.ReadFull(br, lb); err != nil {
			return
		}
		data := make([]byte, binary.BigEndian.Uint16(lb[:2]))
		if _, err := io.ReadFull(br, data); err != nil {
			return
		}
		if port == 443 && e.BlockQUIC {
			continue
		}
		ip := net.ParseIP(host)
		if ip == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			ips, err := e.Resolver.Lookup(ctx, host)
			cancel()
			if err != nil || len(ips) == 0 {
				continue
			}
			ip = ips[0]
		}
		if e.NoLocal && isLocalIP(ip) { // в локальную сеть сервера — нельзя
			continue
		}
		_, _ = pc.WriteToUDP(data, &net.UDPAddr{IP: ip, Port: port})
	}
}

// serveSub — подписка для Happ: GET /sub/<токен>. Название подписки — в заголовке profile-title
// (так его показывает Happ), в теле — ссылка на сервер. Чужой токен — 404, как у обычного сайта.
func (e *Engine) serveSub(c net.Conn, br *bufio.Reader) {
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	body := ""
	if tok := strings.TrimPrefix(req.URL.Path, "/sub/"); tok != req.URL.Path && tok != "" {
		body = e.Share.Sub(tok, req.Host)
	}
	if body == "" {
		_, _ = io.WriteString(c, "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: text/plain; charset=utf-8\r\n"+
		"profile-title: base64:"+base64.StdEncoding.EncodeToString([]byte(happSubTitle))+"\r\n"+
		"profile-update-interval: 24\r\nsubscription-userinfo: upload=0; download=0; total=0; expire=0\r\n"+
		"Content-Length: "+strconv.Itoa(len(enc))+"\r\nConnection: close\r\n\r\n"+enc)
}

// Название подписки и сервера в Happ.
const (
	happSubTitle   = "Для Сумасшедших Яблочников"
	happServerName = "🇰🇿 Mr. Aristocrat"
)

// trojanLink — ссылка для Happ и подобных приложений (Xray / sing-box).
// realHost — имя с настоящим сертификатом («…sslip.io»): тогда без «не проверять сертификат»;
// "" — только самодельный сертификат (подключение по IP, allowInsecure).
func trojanLink(pass, ip string, port int, name, realHost string) string {
	if realHost != "" {
		return "trojan://" + pass + "@" + realHost + ":" + strconv.Itoa(port) +
			"?security=tls&type=tcp&sni=" + realHost + "&alpn=http%2F1.1&fp=chrome#" + urlEscapeFragment(name)
	}
	return "trojan://" + pass + "@" + ip + ":" + strconv.Itoa(port) +
		"?security=tls&type=tcp&sni=www.microsoft.com&alpn=http%2F1.1&fp=chrome&allowInsecure=1#" + urlEscapeFragment(name)
}

func urlEscapeFragment(s string) string {
	const hexd = "0123456789ABCDEF"
	var b []byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_' || ch == '.' {
			b = append(b, ch)
		} else {
			b = append(b, '%', hexd[ch>>4], hexd[ch&15])
		}
	}
	return string(b)
}
