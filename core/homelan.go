package main

// Домашняя сеть разработчика для Privat Version («Ебаная Чукотка»):
//
//	телефон → сервер (Москва) → компьютер-выход (дом) → роутер, NAS, принтер… в его сети.
//
// Компьютер-выход сообщает серверу свои домашние подсети, сервер — приложениям Privat Version;
// приложение отправляет адреса этих подсетей через сервер (Android добавляет их в маршруты VPN).
// Пользователям Happ и всем остальным локальная сеть по-прежнему закрыта (Engine.NoLocal).
// Сам компьютер-выход и порты программы на нём не открываются никому.

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	filesHost = "files.aristonet" // почтовый ящик файлов на сервере (HTTP поверх соединения с сервером)
	homeHost  = "lan.aristonet"   // домашние подсети разработчика (строка «192.168.8.0/24,…»)
)

// lanIP — адрес в локальной сети, но не сам компьютер (127.x) и не служебный.
func lanIP(ip net.IP) bool {
	if lanLoopbackOK && ip != nil && ip.IsLoopback() {
		return true
	}
	return ip != nil && isLocalIP(ip) && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsMulticast() &&
		!ip.IsInterfaceLocalMulticast() && !benchmark.Contains(ip) && !cgnat.Contains(ip) && !ip.Equal(net.IPv4bcast)
}

// lanLoopbackOK — только для тестов: «домашняя сеть» на 127.0.0.1.
var lanLoopbackOK = false

// lanHost — адрес или имя в домашней сети (router.lan, nas.local, 192.168.8.10…).
func lanHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return lanIP(ip)
	}
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	for _, s := range []string{".local", ".lan", ".home", ".home.arpa", ".internal"} {
		if strings.HasSuffix(h, s) {
			return true
		}
	}
	return false
}

// parseNets — «192.168.8.0/24,10.0.0.0/24» (только локальные IPv4-подсети).
func parseNets(s string) []netip.Prefix {
	var out []netip.Prefix
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\r' }) {
		p, err := netip.ParsePrefix(f)
		if err != nil || !p.Addr().Is4() || p.Bits() < 8 || !lanIP(net.IP(p.Addr().AsSlice())) {
			continue
		}
		out = append(out, p.Masked())
		if len(out) == 8 {
			break
		}
	}
	return out
}

func formatNets(p []netip.Prefix) string {
	s := make([]string, len(p))
	for i, x := range p {
		s[i] = x.String()
	}
	return strings.Join(s, ",")
}

// SetHomeNets запоминает домашние подсети разработчика; true — изменились.
func (e *Engine) SetHomeNets(p []netip.Prefix) bool {
	old := e.HomeNets()
	if formatNets(old) == formatNets(p) {
		return false
	}
	e.homeNets.Store(&p)
	return true
}

func (e *Engine) HomeNets() []netip.Prefix {
	if p := e.homeNets.Load(); p != nil {
		return *p
	}
	return nil
}

// inHome — адрес из домашней сети разработчика (идёт через сервер, а не в свою локальную сеть).
func (e *Engine) inHome(host string) bool {
	nets := e.HomeNets()
	if len(nets) == 0 {
		return false
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range nets {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// virtualIf — виртуальные адаптеры (VPN, виртуальные машины, Docker): это не домашняя сеть.
func virtualIf(name string) bool {
	n := strings.ToLower(name)
	for _, s := range []string{"virtual", "vmware", "vbox", "hyper-v", "vethernet", "wsl", "docker", "veth", "br-",
		"tun", "tap", "wg", "warp", "zerotier", "tailscale", "radmin", "hamachi", "loopback", "obhod", "aristocrat"} {
		if strings.Contains(n, s) {
			return true
		}
	}
	return false
}

// localNets — подсети домашней сети этого компьютера.
func localNets() []netip.Prefix {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := map[netip.Prefix]bool{}
	var out []netip.Prefix
	for _, it := range ifs {
		if it.Flags&net.FlagUp == 0 || it.Flags&net.FlagLoopback != 0 || it.Flags&net.FlagPointToPoint != 0 || virtualIf(it.Name) {
			continue
		}
		addrs, _ := it.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.To4() == nil || !lanIP(n.IP) {
				continue
			}
			ones, _ := n.Mask.Size()
			if ones < 16 { // слишком широкая сеть (10.0.0.0/8) — берём /16 вокруг своего адреса
				ones = 16
			}
			ip, _ := netip.AddrFromSlice(n.IP.To4())
			p := netip.PrefixFrom(ip, ones).Masked()
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}

// ownIP — адрес самого этого компьютера.
func ownIP(ip net.IP) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// dialLAN — компьютер-выход: соединение с устройством своей домашней сети.
func (e *Engine) dialLAN(ctx context.Context, host string, port int) (net.Conn, error) {
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		var err error
		if ips, err = net.DefaultResolver.LookupIP(ctx, "ip4", host); err != nil {
			return nil, err
		}
	}
	var last error = errLocal
	for _, ip := range ips {
		if !lanIP(ip) || (e.LANDeny != nil && e.LANDeny(ip, port)) {
			continue
		}
		d := &net.Dialer{Timeout: 8 * time.Second}
		c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}

var socksOK = []byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}

// shareSpecial — сервер: служебные адреса и домашняя сеть для пользователей Privat Version.
// true — соединение обработано.
func (e *Engine) shareSpecial(c net.Conn, br *bufio.Reader, cl *ShareClient, host string, port int) bool {
	switch {
	case host == filesHost && e.Share.Files != nil:
		_, _ = c.Write(socksOK)
		e.Share.Files(c, br, cl)
		return true
	case host == homeHost:
		_, _ = c.Write(socksOK)
		home := ""
		if cl.LAN && e.Share.Home != nil {
			home = e.Share.Home()
		}
		_, _ = io.WriteString(c, home+"\n")
		return true
	case cl.LAN && lanHost(host):
		// Домашняя сеть — только через компьютер-выход; локальная сеть самого сервера закрыта.
		var up net.Conn
		err := errLocal
		if e.Share.ExitLAN != nil {
			up, err = e.Share.ExitLAN(host, port)
		}
		noteConnect(c, host, port, "lan", err)
		if err != nil {
			code := byte(4)
			if errors.Is(err, errLocal) || errors.Is(err, errNoHome) {
				code = 2
			}
			_, _ = c.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0})
			return true
		}
		_, _ = c.Write(socksOK)
		pipe(c, br, up, nil)
		return true
	}
	return false
}

var errNoHome = errors.New("домашняя сеть недоступна: компьютер-выход не подключён")

// exitLANRequest — компьютер-выход: соединение с устройством домашней сети (или список подсетей).
func (e *Engine) exitLANRequest(c net.Conn, br *bufio.Reader, host string, port int) {
	if !e.ExitLAN {
		_, _ = c.Write([]byte{5, 7, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	if host == homeHost {
		_, _ = c.Write(socksOK)
		_, _ = io.WriteString(c, formatNets(localNets())+"\n")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	up, err := e.dialLAN(ctx, host, port)
	cancel()
	noteConnect(c, host, port, "lan", err)
	if err != nil {
		code := byte(4)
		if errors.Is(err, errLocal) {
			code = 2
		}
		_, _ = c.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	_, _ = c.Write(socksOK)
	pipe(c, br, up, nil)
}

// ownPortDeny — компьютер-выход: сам этот компьютер открыт для домашней сети (общие папки и т. п.),
// но не порты программы (прокси, раздача, интерфейс) — чужие не должны ими управлять.
func (a *App) ownPortDeny(ip net.IP, port int) bool {
	if !ip.IsLoopback() && !ownIP(ip) {
		return false
	}
	st := a.settings()
	for _, p := range []int{st.Port, st.DevDirectPort, sharePort, shareTCPPort, shareUDPPort, 47831, 443, 8443} {
		if p == port {
			return true
		}
	}
	return false
}

// sysProxyHome — домашняя сеть разработчика: в Windows она не должна попадать в исключения
// системного прокси («мимо прокси для локальных адресов»), иначе браузер пойдёт в свою сеть.
var sysProxyHome atomic.Pointer[[]netip.Prefix]

// proxyBypass — список исключений системного прокси Windows (ProxyOverride).
func proxyBypass(home []netip.Prefix) string {
	out := []string{"localhost", "127.*"}
	for _, b := range []string{"10.0.0.0/8", "192.168.0.0/16", "172.16.0.0/12", "169.254.0.0/16"} {
		p := netip.MustParsePrefix(b)
		if p.Bits()%8 != 0 { // 172.16.0.0/12 — шестнадцать сетей /16
			base := p.Addr().As4()
			for i := 0; i < 1<<(16-p.Bits()); i++ {
				c := netip.PrefixFrom(netip.AddrFrom4([4]byte{base[0], base[1] + byte(i), 0, 0}), 16)
				out = append(out, bypassExpand(c, home)...)
			}
			continue
		}
		out = append(out, bypassExpand(p, home)...)
	}
	return strings.Join(append(out, "<local>"), ";")
}

func bypassExpand(p netip.Prefix, ex []netip.Prefix) []string {
	hit := false
	for _, x := range ex {
		if x.Overlaps(p) {
			if x.Bits() <= p.Bits() {
				return nil // вся сеть — домашняя разработчика: через прокси
			}
			hit = true
		}
	}
	a := p.Addr().As4()
	if !hit {
		parts := make([]string, p.Bits()/8)
		for i := range parts {
			parts[i] = strconv.Itoa(int(a[i]))
		}
		return []string{strings.Join(parts, ".") + ".*"}
	}
	if p.Bits() >= 24 {
		return nil
	}
	var out []string
	for i := 0; i < 256; i++ {
		b := a
		b[p.Bits()/8] = byte(i)
		out = append(out, bypassExpand(netip.PrefixFrom(netip.AddrFrom4(b), p.Bits()+8), ex)...)
	}
	return out
}
