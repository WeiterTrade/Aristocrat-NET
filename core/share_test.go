package main

import (
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var (
	shareRxOnce sync.Once
	shareRx     *Share
	shareRxLog  atomic.Pointer[func(string, ...any)]
)

func TestShareSendReceive(t *testing.T) {
	// Приёмник продолжает слушать после теста: его сообщения после конца теста не пишем в t.Logf
	// (иначе при повторном прогоне тестов — паника «Log after test has completed»).
	var done atomic.Bool
	t.Cleanup(func() { done.Store(true) })
	logf := func(f string, a ...any) {
		if !done.Load() {
			t.Logf(f, a...)
		}
	}
	// Порт передачи мостов постоянный и после теста остаётся занятым: приёмник — один на все прогоны.
	shareRxOnce.Do(func() {
		// Свободный порт вместо постоянного 47812: тот может быть занят на сервере сборки.
		if l, err := net.Listen("tcp4", "127.0.0.1:0"); err == nil {
			shareTCPPort = l.Addr().(*net.TCPAddr).Port
			l.Close()
		}
		shareRx = NewShare(func(f string, a ...any) {
			if l := shareRxLog.Load(); l != nil {
				(*l)(f, a...)
			}
		})
		shareRx.Listen()
		// ждём, пока приёмник действительно начнёт слушать (под -race запуск бывает медленным)
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if c, err := net.DialTimeout("tcp4", "127.0.0.1:"+itoa(shareTCPPort), time.Second); err == nil {
				c.Close()
				break
			}
		}
	})
	shareRxLog.Store(&logf)
	rx := shareRx
	tx := NewShare(logf)
	tx.Name = "Телефон"
	if err := tx.Send("127.0.0.1", "Bridge obfs4 1.2.3.4:443 FP cert=x iat-mode=0\n\nwebtunnel [::1]:443 FP url=https://x/y"); err != nil {
		t.Fatal(err)
	}
	o := rx.Offer()
	for end := time.Now().Add(3 * time.Second); o == nil && time.Now().Before(end); o = rx.Offer() {
		time.Sleep(20 * time.Millisecond) // приёмник мог ещё не дописать предложение
	}
	if o == nil || o.Count != 2 || o.From != "Телефон" {
		t.Fatalf("предложение: %+v", o)
	}
	if _, ok := rx.Take("чужой"); ok {
		t.Fatal("взято по неверному id")
	}
	text, ok := rx.Take(o.ID)
	if !ok || len(splitBridgeLines(text)) != 2 || rx.Offer() != nil {
		t.Fatalf("Take: %q %v", text, ok)
	}
}
