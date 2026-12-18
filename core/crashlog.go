package main

import (
	"os"
	"path/filepath"
	"strings"
)

// lastCrash — сообщение об аварии прошлого запуска (начало, без хвоста).
var lastCrash string

var crashFile *os.File // держим открытым до конца работы

// startCrashLog — у программы без консоли сообщение об аварии пропадает; пишем его в crash.txt.
func startCrashLog(dir string) {
	p := filepath.Join(dir, "crash.txt")
	if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
		_ = os.Rename(p, filepath.Join(dir, "crash-last.txt"))
		l := strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n")
		if len(l) > 40 {
			l = l[:40]
		}
		lastCrash = strings.Join(l, "\n")
	}
	_ = os.MkdirAll(dir, 0o700)
	if f, err := os.Create(p); err == nil {
		crashFile = f
		crashToFile(f)
	}
}
