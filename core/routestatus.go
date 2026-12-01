package main

// Маршрут «Ебаная Чукотка» для главного экрана Edward Version (Windows, Linux):
// на связи ли сервер, отклик и страна IP, который видят сайты (Казахстан — значит, выход через
// компьютер «Старого»; иначе сервер открывает сайты сам).

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

// RTT — последний отклик сервера.
func (d *DevLink) RTT() time.Duration {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.rtt
}

var exitInfo struct {
	sync.Mutex
	cc      string
	at      time.Time
	running bool
}

// exitCountry — страна IP, который видят сайты через сервер ("" — ещё неизвестно). Проверка — в фоне, раз в минуту.
func exitCountry(l *DevLink) string {
	exitInfo.Lock()
	defer exitInfo.Unlock()
	if l == nil || !l.WaitReady(0) {
		exitInfo.cc = ""
		return ""
	}
	if !exitInfo.running && time.Since(exitInfo.at) > time.Minute {
		exitInfo.running = true
		go func() {
			cc := fetchExitCountry(l)
			exitInfo.Lock()
			exitInfo.running = false
			exitInfo.at = time.Now()
			if cc == "" { // не вышло — повторить через 15 секунд
				exitInfo.at = exitInfo.at.Add(-45 * time.Second)
			}
			exitInfo.cc = cc
			exitInfo.Unlock()
		}()
	}
	return exitInfo.cc
}

func fetchExitCountry(l *DevLink) string {
	tr := &http.Transport{
		Proxy: nil,
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			c, err := l.Dial(ctx, "api.country.is", 443)
			if err != nil {
				return nil, err
			}
			tc := tls.Client(c, &tls.Config{ServerName: "api.country.is"})
			if err := tc.HandshakeContext(ctx); err != nil {
				c.Close()
				return nil, err
			}
			return tc, nil
		},
	}
	defer tr.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://api.country.is/", nil)
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var v struct {
		Country string `json:"country"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&v) != nil {
		return ""
	}
	return v.Country
}

// routeState — для главного экрана Edward Version. Вызывается из state() под a.mu.
func (a *App) routeState() map[string]any {
	if edition != "edward" {
		return nil
	}
	m := map[string]any{"moscow": a.s.Route == RouteMoscow, "on": a.eng != nil && a.eng.Running()}
	if a.eng == nil {
		return m
	}
	l := a.eng.devLink()
	if l == nil {
		return m
	}
	m["server"] = l.State()
	m["rtt"] = l.RTT().Milliseconds()
	m["exit_cc"] = exitCountry(l)
	return m
}
