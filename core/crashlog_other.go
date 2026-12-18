//go:build !windows

package main

import "os"

func crashToFile(*os.File) {}
