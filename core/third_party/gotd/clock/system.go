package clock

import (
	"sync/atomic"
	"time"
)

type systemTimer struct {
	timer *time.Timer
}

func (s systemTimer) C() <-chan time.Time {
	return s.timer.C
}

func (s systemTimer) Reset(d time.Duration) {
	s.timer.Reset(d)
}

func (s systemTimer) Stop() bool {
	return s.timer.Stop()
}

type systemTicker struct {
	ticker *time.Ticker
}

func (s systemTicker) C() <-chan time.Time {
	return s.ticker.C
}

func (s systemTicker) Stop() {
	s.ticker.Stop()
}

func (s systemTicker) Reset(d time.Duration) {
	s.ticker.Reset(d)
}

type systemClock struct{}

func (clock systemClock) Ticker(d time.Duration) Ticker {
	return systemTicker{ticker: time.NewTicker(d)}
}

func (systemClock) Timer(d time.Duration) Timer {
	return systemTimer{timer: time.NewTimer(d)}
}

func (systemClock) Now() time.Time { return time.Now().Add(time.Duration(offset.Load())) }

// offset — поправка к часам компьютера по времени серверов Telegram (если часы на
// компьютере спешат или отстают, Telegram отвечает «msg_id too high/low»).
var offset atomic.Int64

// SetOffset задаёт поправку часов.
func SetOffset(d time.Duration) { offset.Store(int64(d)) }

// Offset — текущая поправка часов.
func Offset() time.Duration { return time.Duration(offset.Load()) }

// System Clock.
var System Clock = systemClock{}
