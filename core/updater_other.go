//go:build !windows

package main

import "errors"

func runInstaller(string) error {
	return errors.New("установка поддерживается только в Windows")
}
