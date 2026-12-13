package main

// Вход в прокси раздачи (сборка разработчика): SOCKS5 с логином и паролем.
// Логин — номер установки пользователя, пароль — сведения о нём (devInfo).
// Заодно считается трафик каждого пользователя для журнала разработчика.

import (
	"bufio"
	"net"
	"net/http"
	"sync/atomic"
)

type ShareClient struct {
	Up, Down, Active atomic.Int64
	Exit             bool   // это не пользователь, а компьютер-выход (соединение для чужого трафика)
	ID               string // номер установки приложения Privat Version ("" — Happ и др.: без файлов)
	LAN              bool   // пускать в домашнюю сеть разработчика (через компьютер-выход)
}

type ShareAuth struct {
	// Check — пускать ли пользователя; nil — нет.
	Check func(user, pass string) *ShareClient
	// OnExit — пришло соединение от компьютера-выхода: держать его, пока не понадобится
	// (возвращается, когда соединение использовано или устарело).
	OnExit func(c net.Conn, br *bufio.Reader)
	// Exit — соединение с сайтом через компьютер-выход (ошибка — выхода нет, идём сами).
	Exit func(host string, port int) (net.Conn, error)
	// Trojan — вход по протоколу Trojan (Happ на iPhone и др.): hex(SHA224(пароль)); nil — не пускать.
	Trojan func(hash string) *ShareClient
	// Sub — подписка для Happ (GET /sub/<токен>): содержимое; "" — нет такой подписки.
	// host — адрес сервера, по которому пришёл запрос (из заголовка Host).
	Sub func(token, host string) string
	// ExitLAN — соединение с домашней сетью разработчика через компьютер-выход (только для LAN-клиентов).
	ExitLAN func(host string, port int) (net.Conn, error)
	// Home — домашние подсети разработчика («192.168.8.0/24,…»; "" — выход не подключён).
	Home func() string
	// Files — почтовый ящик файлов (HTTP поверх этого соединения) для пользователя cl.
	Files func(c net.Conn, br *bufio.Reader, cl *ShareClient)
	// Web — страницы и файлы «Хранилища» для ссылок «Поделиться» (GET /s/…, /d/…); nil — нет.
	Web http.Handler
}

// countConn считает байты соединения пользователя раздачи.
type countConn struct {
	net.Conn
	owner atomic.Pointer[ShareClient]
}

func (c *countConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if o := c.owner.Load(); o != nil && n > 0 {
		o.Up.Add(int64(n))
	}
	return n, err
}

func (c *countConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if o := c.owner.Load(); o != nil && n > 0 {
		o.Down.Add(int64(n))
	}
	return n, err
}

// CloseWrite — полузакрытие (конец ответа), как у обычного TCP-соединения.
func (c *countConn) CloseWrite() error {
	if tc, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return tc.CloseWrite()
	}
	return c.Conn.Close()
}
