package main

// «Защита портов» (сборка разработчика, Windows): брандмауэр закрывает все входящие TCP-порты,
// кроме отмеченных (раздача, Jellyfin, удалённый рабочий стол и т. п.).
//
// Как это сделано: включается брандмауэр Windows, ставятся два правила — «разрешить» для
// отмеченных портов и «запретить» для всех остальных (запрет сильнее любых других правил,
// поэтому закрываются и порты, которые открыли другие программы). Перед этим сохраняется копия
// настроек брандмауэра: «Снять защиту» возвращает всё как было.
//
// Чтобы не потерять доступ к серверу: после включения программа спрашивает «Доступ есть?».
// Нет ответа за 90 секунд (например, отвалился удалённый рабочий стол) — всё возвращается само.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	guardAllow = "AristocratNET-guard-allow"
	guardBlock = "AristocratNET-guard-block"
	guardWait  = 90 // секунд на подтверждение «доступ есть»
)

// guardPort — порт в списке защиты.
type guardPort struct {
	Port   int
	Proc   string // программа, которая его слушает ("" — сейчас не слушается)
	Note   string // пояснение («удалённый рабочий стол» и т. п.)
	Keep   bool   // оставить открытым
	Locked bool   // закрывать нельзя (потеряется доступ к серверу)
}

// knownPorts — пояснения к частым портам Windows.
var knownPorts = map[int]string{
	135:   "служба RPC Windows — снаружи не нужна",
	139:   "общий доступ к файлам (старый) — снаружи опасно",
	445:   "общий доступ к файлам (SMB) — снаружи опасно",
	2869:  "UPnP — снаружи не нужен",
	3389:  "удалённый рабочий стол",
	5040:  "служба Windows — снаружи не нужна",
	5357:  "обнаружение устройств — снаружи не нужно",
	5985:  "удалённое управление Windows — снаружи опасно",
	7680:  "обновления Windows от соседних компьютеров",
	8096:  "Jellyfin",
	8920:  "Jellyfin (HTTPS)",
	13378: "Audiobookshelf",
}

// guardDefaults — что оставить открытым по умолчанию.
func guardDefaults(ports []guardPort, ownProc string, rdp int) []guardPort {
	for i := range ports {
		p := &ports[i]
		proc := strings.ToLower(p.Proc)
		if p.Note == "" {
			p.Note = knownPorts[p.Port]
		}
		switch {
		case p.Port == rdp:
			p.Keep, p.Locked = true, true
			p.Note = "удалённый рабочий стол — закрывать нельзя, потеряете доступ"
		case ownProc != "" && proc == strings.ToLower(ownProc):
			p.Keep = true
			p.Note = "Aristocrat NET"
		case strings.Contains(proc, "jellyfin"):
			p.Keep = true
			p.Note = "Jellyfin"
		case strings.Contains(proc, "audiobookshelf"):
			p.Keep = true
			p.Note = "Audiobookshelf"
		}
	}
	return ports
}

// addGuardPort — добавить порт, если его ещё нет в списке.
func addGuardPort(ports []guardPort, p guardPort) []guardPort {
	for _, x := range ports {
		if x.Port == p.Port {
			return ports
		}
	}
	return append(ports, p)
}

func sortGuard(ports []guardPort) {
	sort.Slice(ports, func(i, j int) bool { return ports[i].Port < ports[j].Port })
}

// portRanges — список портов для netsh: «443,3389,8096».
func portList(ports []int) string {
	s := make([]string, len(ports))
	for i, p := range ports {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, ",")
}

// blockRanges — все порты 1–65535, кроме оставленных: «1-442,444-3388,3390-65535».
func blockRanges(keep []int) string {
	k := append([]int(nil), keep...)
	sort.Ints(k)
	var parts []string
	from := 1
	for _, p := range k {
		if p < from || p > 65535 {
			continue
		}
		if p > from {
			parts = append(parts, rng(from, p-1))
		}
		from = p + 1
	}
	if from <= 65535 {
		parts = append(parts, rng(from, 65535))
	}
	return strings.Join(parts, ",")
}

func rng(a, b int) string {
	if a == b {
		return strconv.Itoa(a)
	}
	return fmt.Sprintf("%d-%d", a, b)
}

func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// guardScript — сценарий PowerShell (выполняется с правами администратора).
// backup — копия настроек брандмауэра до защиты; okFile — подтверждение «доступ есть»;
// cancelFile — «вернуть сейчас»; result — сюда пишется итог: applied | error: … | rolledback.
func guardScript(keep []int, rdp int, backup, okFile, cancelFile, result string) string {
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("$bak=%s; $ok=%s; $cancel=%s; $res=%s", psQuote(backup), psQuote(okFile), psQuote(cancelFile), psQuote(result))
	w("Remove-Item -LiteralPath $ok,$cancel -ErrorAction SilentlyContinue")
	w("function Back { if (Test-Path -LiteralPath $bak) { netsh advfirewall import $bak | Out-Null; Remove-Item -LiteralPath $bak } else { netsh advfirewall firewall delete rule name=%s | Out-Null; netsh advfirewall firewall delete rule name=%s | Out-Null } }", guardAllow, guardBlock)
	w("if (-not (Test-Path -LiteralPath $bak)) { netsh advfirewall export $bak | Out-Null; if ($LASTEXITCODE -ne 0) { Set-Content -LiteralPath $res -Encoding UTF8 -Value 'error: не удалось сохранить копию настроек брандмауэра'; exit } }")
	w("netsh advfirewall firewall delete rule name=%s | Out-Null", guardAllow)
	w("netsh advfirewall firewall delete rule name=%s | Out-Null", guardBlock)
	w("$e = 0")
	w("netsh advfirewall firewall add rule name=%s dir=in action=allow protocol=TCP localport=%s profile=any | Out-Null; $e += $LASTEXITCODE", guardAllow, portList(keep))
	if rdp > 0 {
		// удалённый рабочий стол работает и по UDP (быстрее); без него — только по TCP
		w("netsh advfirewall firewall add rule name=%s dir=in action=allow protocol=UDP localport=%d profile=any | Out-Null", guardAllow, rdp)
	}
	w("netsh advfirewall firewall add rule name=%s dir=in action=block protocol=TCP localport=%s profile=any | Out-Null; $e += $LASTEXITCODE", guardBlock, blockRanges(keep))
	w("netsh advfirewall set allprofiles state on | Out-Null; $e += $LASTEXITCODE")
	w("if ($e -ne 0) { Back; Set-Content -LiteralPath $res -Encoding UTF8 -Value \"error: брандмауэр не принял правила (код $e)\"; exit }")
	w("Set-Content -LiteralPath $res -Encoding UTF8 -Value 'applied'")
	w("$end = (Get-Date).AddSeconds(%d)", guardWait)
	w("while ((Get-Date) -lt $end) {")
	w("  if (Test-Path -LiteralPath $ok) { Remove-Item -LiteralPath $ok; Set-Content -LiteralPath $res -Encoding UTF8 -Value 'kept'; exit }")
	w("  if (Test-Path -LiteralPath $cancel) { break }")
	w("  Start-Sleep -Milliseconds 500")
	w("}")
	w("Remove-Item -LiteralPath $cancel -ErrorAction SilentlyContinue")
	w("Back")
	w("Set-Content -LiteralPath $res -Encoding UTF8 -Value 'rolledback'")
	return b.String()
}

// unguardScript — снять защиту: вернуть настройки брандмауэра, какие были до неё.
func unguardScript(backup, result string) string {
	return fmt.Sprintf("$bak=%s; $res=%s\n"+
		"if (Test-Path -LiteralPath $bak) { netsh advfirewall import $bak | Out-Null; Remove-Item -LiteralPath $bak }\n"+
		"netsh advfirewall firewall delete rule name=%s | Out-Null\n"+
		"netsh advfirewall firewall delete rule name=%s | Out-Null\n"+
		"Set-Content -LiteralPath $res -Encoding UTF8 -Value 'removed'\n", psQuote(backup), psQuote(result), guardAllow, guardBlock)
}
