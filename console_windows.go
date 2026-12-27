//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

var procAttachConsole = windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")

// attachConsole reconnects output to the parent console. It only succeeds for
// GUI-subsystem builds started from a terminal; a console build is already
// attached and simply falls back to os.Stdout.
func attachConsole() (*os.File, bool) {
	const attachParentProcess = ^uintptr(0) // (DWORD)-1
	r, _, _ := procAttachConsole.Call(attachParentProcess)
	if r == 0 {
		return nil, false
	}
	f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0)
	if err != nil {
		return nil, false
	}
	return f, true
}
