//go:build !dev

package main

// Пользовательская сборка: раздела разработчика и раздачи нет (см. devserver.go).

import "errors"

const devBuild = false

var errNoDev = errors.New("недоступно в этой сборке")

type DevServer struct{}

func (d *DevServer) On() bool                          { return false }
func (d *DevServer) Start() error                      { return errNoDev }
func (d *DevServer) Stop()                             {}
func (d *DevServer) Status() string                    { return "" }
func (d *DevServer) Code() (string, error)             { return "", errNoDev }
func (d *DevServer) ExportKey() (string, error)        { return "", errNoDev }
func (d *DevServer) ImportKey(string) error            { return errNoDev }
func (d *DevServer) SaveKey(string) error              { return errNoDev }
func (d *DevServer) SaveKeyToCloud() ([]string, error) { return nil, errNoDev }
func (d *DevServer) JournalText() string               { return "" }
func (d *DevServer) ClearJournal()                     {}
func (d *DevServer) ExitOn() bool                      { return false }
func (d *DevServer) ExitStatus() string                { return "" }
func (d *DevServer) HappLink() (string, error)         { return "", errNoDev }
func (d *DevServer) HappSubURL() (string, error)       { return "", errNoDev }
func (d *DevServer) StorageURL() (string, error)       { return "", errNoDev }
func (d *DevServer) ACMEStatus() string                { return "" }
func (d *DevServer) NewHappKey()                       {}
func (d *DevServer) localBox() fileBox                 { return nil }

func CloudDirs() []string { return nil }

func (a *App) devUnlock(string) error   { return errNoDev }
func (a *App) devLock()                 {}
func (a *App) devSetShare(bool) error   { return errNoDev }
func (a *App) devSetExit(bool) error    { return errNoDev }
func (a *App) devInit()                 {}
func (a *App) devStop()                 {}
func (a *App) devState() map[string]any { return map[string]any{"build": false} }

// Бот «Хранилища» есть только в сборке разработчика.
type storTG struct{}

func (d *DevServer) storTG() *storTG            { return &storTG{} }
func (s *storTG) Status() string                { return "только в сборке разработчика" }
func (s *storTG) SetToken(string) error         { return errNoDev }
func (s *storTG) VPNStatus() string             { return "" }
func (s *storTG) SetVPN(string) (int, error)    { return 0, errNoDev }
func (s *storTG) ClearVPN()                     {}
func (s *storTG) CheckVPN()                     {}
func (s *storTG) VPNList() ([]storVPNRow, bool) { return nil, true }
func (s *storTG) SelectVPN(string) error        { return errNoDev }

type storVPNRow struct {
	ID, Name, Ping string
	Picked, Used   bool
}
