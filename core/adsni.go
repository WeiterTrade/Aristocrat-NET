package main

// Блокировка рекламы, когда имя сервера неизвестно: браузер узнал адрес сам (шифрованный DNS
// в Chrome, «Частный DNS» Android) и подключается по IP. Тогда имя берётся из начала соединения:
// у HTTPS — из ClientHello (поле SNI), у HTTP — из заголовка Host. Так же делает AdGuard.

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"time"
)

// fakeDNS — адрес DNS внутри VPN Android. Не адрес публичного DNS (1.1.1.1): иначе Chrome и Android
// сами переходят на шифрованный DNS этого провайдера, и программа не видит имён сайтов.
const fakeDNS = "10.111.222.53"

// firstName — имя сервера из начала соединения ("" — не удалось узнать).
func firstName(first []byte) string {
	if len(first) > 5 && first[0] == 0x16 {
		return tlsSNI(first)
	}
	return httpHost(first)
}

// tlsSNI достаёт имя из ClientHello.
func tlsSNI(b []byte) string {
	if len(b) < 5+4 || b[0] != 0x16 {
		return ""
	}
	p := b[5:]     // запись TLS
	if p[0] != 1 { // ClientHello
		return ""
	}
	p = p[4:]
	skip := func(n int) bool {
		if n > len(p) {
			return false
		}
		p = p[n:]
		return true
	}
	if !skip(2 + 32) { // версия и random
		return ""
	}
	if len(p) < 1 || !skip(1+int(p[0])) { // session id
		return ""
	}
	if len(p) < 2 || !skip(2+int(binary.BigEndian.Uint16(p))) { // шифры
		return ""
	}
	if len(p) < 1 || !skip(1+int(p[0])) { // сжатие
		return ""
	}
	if len(p) < 2 {
		return ""
	}
	ext := p[2:]
	if l := int(binary.BigEndian.Uint16(p)); l < len(ext) {
		ext = ext[:l]
	}
	for len(ext) >= 4 {
		typ, l := binary.BigEndian.Uint16(ext), int(binary.BigEndian.Uint16(ext[2:]))
		ext = ext[4:]
		if l > len(ext) {
			return ""
		}
		if typ == 0 { // server_name
			d := ext[:l]
			if len(d) < 5 || d[2] != 0 {
				return ""
			}
			n := int(binary.BigEndian.Uint16(d[3:]))
			if 5+n > len(d) {
				return ""
			}
			return strings.ToLower(string(d[5 : 5+n]))
		}
		ext = ext[l:]
	}
	return ""
}

// httpHost — имя из заголовка Host обычного HTTP-запроса.
func httpHost(b []byte) string {
	s := string(b)
	if i := strings.IndexByte(s, ' '); i <= 0 || i > 8 || strings.ToUpper(s[:i]) != s[:i] {
		return ""
	}
	for _, l := range strings.Split(s, "\r\n")[1:] {
		if l == "" {
			break
		}
		if k, v, ok := strings.Cut(l, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "host") {
			h := strings.TrimSpace(v)
			if hh, _, err := net.SplitHostPort(h); err == nil {
				h = hh
			}
			return strings.ToLower(h)
		}
	}
	return ""
}

// serveTCPDNS — DNS по TCP на адрес fakeDNS (длинные ответы): отвечаем сами, как и по UDP.
func (e *Engine) serveTCPDNS(c net.Conn, br *bufio.Reader) {
	for {
		_ = c.SetReadDeadline(time.Now().Add(30 * time.Second))
		lb := make([]byte, 2)
		if _, err := io.ReadFull(br, lb); err != nil {
			return
		}
		q := make([]byte, binary.BigEndian.Uint16(lb))
		if _, err := io.ReadFull(br, q); err != nil {
			return
		}
		resp := e.answerDNS(q)
		if resp == nil {
			return
		}
		out := binary.BigEndian.AppendUint16(nil, uint16(len(resp)))
		if _, err := c.Write(append(out, resp...)); err != nil {
			return
		}
	}
}
