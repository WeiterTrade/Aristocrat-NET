package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func crashToFile(f *os.File) {
	_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(f.Fd()))
}
