package main

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

// failUp — путь, через который ничего не открывается (как заблокированный DoH на Чукотке).
type failUp struct{ n atomic.Int32 }

func (f *failUp) Name() string                 { return StratDev }
func (f *failUp) Enabled() bool                { return true }
func (f *failUp) WaitReady(time.Duration) bool { return true }
func (f *failUp) Dial(ctx context.Context, host string, port int) (net.Conn, error) {
	f.n.Add(1)
	return nil, errors.New("connection reset")
}

// DNS к DoH-серверам идёт через указанный путь (Via); если DoH недоступен — не больше трёх
// попыток, потом 2 минуты сразу системный DNS, без новых попыток DoH.
func TestResolverViaAndBreaker(t *testing.T) {
	up := &failUp{}
	r := NewResolver("cloudflare", nil)
	r.Via = func() Upstream { return up }
	r.Lookup(context.Background(), "nonexistent.invalid")
	first := up.n.Load()
	if first == 0 || first > 3 {
		t.Fatalf("попыток DoH через путь: %d", first)
	}
	if !time.Now().Before(r.dohDown) {
		t.Fatal("DoH не помечен недоступным")
	}
	r.Lookup(context.Background(), "nonexistent2.invalid")
	if up.n.Load() != first {
		t.Fatal("после отказа DoH снова пробует DoH")
	}
}
