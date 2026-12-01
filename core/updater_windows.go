//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// runInstaller запускает установщик без вопросов (Windows спросит права администратора).
// Программу после этого нужно закрыть: установщик заменит её и запустит снова.
func runInstaller(path string) error {
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(path)
	args, _ := windows.UTF16PtrFromString("/VERYSILENT /SUPPRESSMSGBOXES /NORESTART /SP-")
	err := windows.ShellExecute(0, verb, file, args, nil, windows.SW_SHOWNORMAL)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return errors.New("Windows не дала прав администратора — обновление не установлено")
	}
	return err
}
