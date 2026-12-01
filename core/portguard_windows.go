//go:build windows

package main

// «Защита портов» в Windows: какие порты сейчас открыты и запуск правил брандмауэра
// с правами администратора (см. portguard.go).

import (
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	modIphlp                = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = modIphlp.NewProc("GetExtendedTcpTable")
)

const tcpTableOwnerPidListener = 3

// tcpListeners — порты, которые слушают программы (кроме доступных только с этого компьютера).
func tcpListeners() []guardPort {
	type l struct {
		port int
		pid  uint32
	}
	var found []l
	for _, af := range []uint32{windows.AF_INET, windows.AF_INET6} {
		var size uint32
		procGetExtendedTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, uintptr(af), tcpTableOwnerPidListener, 0)
		if size == 0 {
			continue
		}
		buf := make([]byte, size+1024)
		size = uint32(len(buf))
		r, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(af), tcpTableOwnerPidListener, 0)
		if r != 0 {
			continue
		}
		n := int(binary.LittleEndian.Uint32(buf))
		if af == windows.AF_INET {
			// MIB_TCPROW_OWNER_PID: state, localAddr, localPort, remoteAddr, remotePort, pid (по 4 байта)
			for i := 0; i < n; i++ {
				o := 4 + i*24
				if o+24 > len(buf) {
					break
				}
				ip := net.IP(buf[o+4 : o+8])
				port := int(binary.BigEndian.Uint16(buf[o+8 : o+10]))
				if ip.IsLoopback() {
					continue
				}
				found = append(found, l{port, binary.LittleEndian.Uint32(buf[o+20:])})
			}
		} else {
			// MIB_TCP6ROW_OWNER_PID: localAddr[16], scope, localPort, remoteAddr[16], scope, remotePort, state, pid
			for i := 0; i < n; i++ {
				o := 4 + i*56
				if o+56 > len(buf) {
					break
				}
				ip := net.IP(buf[o : o+16])
				port := int(binary.BigEndian.Uint16(buf[o+20 : o+22]))
				if ip.IsLoopback() {
					continue
				}
				found = append(found, l{port, binary.LittleEndian.Uint32(buf[o+52:])})
			}
		}
	}
	var res []guardPort
	for _, f := range found {
		res = addGuardPort(res, guardPort{Port: f.port, Proc: procName(f.pid)})
	}
	return res
}

func procName(pid uint32) string {
	switch pid {
	case 0:
		return ""
	case 4:
		return "System"
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "служба Windows"
	}
	defer windows.CloseHandle(h)
	b := make([]uint16, 1024)
	n := uint32(len(b))
	if windows.QueryFullProcessImageName(h, 0, &b[0], &n) != nil {
		return "служба Windows"
	}
	return filepath.Base(windows.UTF16ToString(b[:n]))
}

// rdpPort — порт удалённого рабочего стола (0 — выключен).
func rdpPort() int {
	port := 3389
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Terminal Server\WinStations\RDP-Tcp`, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetIntegerValue("PortNumber"); err == nil && v > 0 && v < 65536 {
			port = int(v)
		}
		k.Close()
	}
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Terminal Server`, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetIntegerValue("fDenyTSConnections"); err == nil && v == 1 {
			port = 0
		}
		k.Close()
	}
	return port
}

// guardList — порты для страницы «Защита портов».
func guardList() ([]guardPort, int) {
	ports := tcpListeners()
	rdp := rdpPort()
	if rdp > 0 {
		ports = addGuardPort(ports, guardPort{Port: rdp, Proc: "удалённый рабочий стол"})
	}
	own := ""
	if exe, err := os.Executable(); err == nil {
		own = filepath.Base(exe)
	}
	// порты раздачи — открыты, даже если раздача сейчас выключена
	for _, p := range []int{443, 8443} {
		ports = addGuardPort(ports, guardPort{Port: p, Proc: own})
	}
	ports = guardDefaults(ports, own, rdp)
	sortGuard(ports)
	return ports, rdp
}

func guardPaths(dir string) (backup, ok, cancel, result string) {
	return filepath.Join(dir, "firewall-backup.wfw"), filepath.Join(dir, "guard-ok"),
		filepath.Join(dir, "guard-cancel"), filepath.Join(dir, "guard-result.txt")
}

func guardActive(dir string) bool {
	b, _, _, _ := guardPaths(dir)
	_, err := os.Stat(b)
	return err == nil
}

// runElevated — PowerShell со сценарием от имени администратора (Windows спросит разрешение).
// Сценарий — файлом в UTF-8 с BOM: так PowerShell верно читает русские пути.
func runElevated(dir, script string) error {
	ps1 := filepath.Join(dir, "guard.ps1")
	if err := os.WriteFile(ps1, append([]byte{0xEF, 0xBB, 0xBF}, script...), 0o600); err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString("powershell.exe")
	args, _ := windows.UTF16PtrFromString(`-NoProfile -NonInteractive -ExecutionPolicy Bypass -WindowStyle Hidden -File "` + ps1 + `"`)
	err := windows.ShellExecute(0, verb, file, args, nil, windows.SW_HIDE)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return errors.New("Windows не дала прав администратора — ничего не изменено")
	}
	return err
}

// waitResult — ждать итог сценария (пусто — не дождались).
func waitResult(path string, d time.Duration, want ...string) string {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		s := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
		for _, w := range want {
			if strings.HasPrefix(s, w) {
				return s
			}
		}
	}
	return ""
}

// guardApply включает защиту; потом нужно подтвердить guardConfirm в течение guardWait секунд.
func guardApply(dir string, ports []guardPort, rdp int) error {
	var keep []int
	for _, p := range ports {
		if p.Keep || p.Locked {
			keep = append(keep, p.Port)
		}
	}
	backup, ok, cancel, result := guardPaths(dir)
	_ = os.Remove(result)
	if err := runElevated(dir, guardScript(keep, rdp, backup, ok, cancel, result)); err != nil {
		return err
	}
	switch r := waitResult(result, 40*time.Second, "applied", "error"); {
	case r == "":
		return errors.New("брандмауэр не ответил — защита не включена")
	case strings.HasPrefix(r, "error"):
		return errors.New(strings.TrimSpace(strings.TrimPrefix(r, "error:")))
	}
	return nil
}

// guardConfirm — «доступ есть, оставить» (false — не успели, всё уже вернулось).
func guardConfirm(dir string, keep bool) bool {
	_, ok, cancel, result := guardPaths(dir)
	if !keep {
		_ = os.WriteFile(cancel, []byte("1"), 0o600)
		waitResult(result, 10*time.Second, "rolledback")
		return false
	}
	_ = os.WriteFile(ok, []byte("1"), 0o600)
	if waitResult(result, 5*time.Second, "kept", "rolledback") == "kept" {
		return true
	}
	_ = os.Remove(ok)
	return false
}

// guardRemove — снять защиту (вернуть брандмауэр, каким он был).
func guardRemove(dir string) error {
	backup, _, _, result := guardPaths(dir)
	_ = os.Remove(result)
	if err := runElevated(dir, unguardScript(backup, result)); err != nil {
		return err
	}
	if waitResult(result, 30*time.Second, "removed") == "" {
		return errors.New("брандмауэр не ответил")
	}
	return nil
}
