package main

import (
	"strings"
	"testing"
)

func TestBlockRanges(t *testing.T) {
	for keep, want := range map[string]string{
		"":              "1-65535",
		"443,3389,8096": "1-442,444-3388,3390-8095,8097-65535",
		"1,65535":       "2-65534",
		"443,444":       "1-442,445-65535",
	} {
		var k []int
		for _, s := range strings.Split(keep, ",") {
			if s != "" {
				n := 0
				for _, c := range s {
					n = n*10 + int(c-'0')
				}
				k = append(k, n)
			}
		}
		if got := blockRanges(k); got != want {
			t.Errorf("%q: %s", keep, got)
		}
	}
}

func TestGuardDefaults(t *testing.T) {
	ps := guardDefaults([]guardPort{{Port: 445, Proc: "System"}, {Port: 3390, Proc: "svchost.exe"},
		{Port: 8096, Proc: "jellyfin.exe"}, {Port: 443, Proc: "Obhod.exe"}, {Port: 5000, Proc: "x.exe"}}, "obhod.exe", 3390)
	want := map[int][2]bool{445: {false, false}, 3390: {true, true}, 8096: {true, false}, 443: {true, false}, 5000: {false, false}}
	for _, p := range ps {
		if w := want[p.Port]; p.Keep != w[0] || p.Locked != w[1] {
			t.Errorf("%d: keep %v locked %v", p.Port, p.Keep, p.Locked)
		}
	}
}

func TestGuardScript(t *testing.T) {
	s := guardScript([]int{443, 3389}, 3389, `C:\Users\Олег\it's\b.wfw`, "ok", "c", "r")
	for _, w := range []string{"localport=443,3389 ", "localport=1-442,444-3388,3390-65535 ", "protocol=UDP localport=3389",
		`'C:\Users\Олег\it''s\b.wfw'`, "AddSeconds(90)", "state on"} {
		if !strings.Contains(s, w) {
			t.Errorf("нет %q в сценарии", w)
		}
	}
}
