//go:build windows

package desktop

import "syscall"

// whisperSysProcAttr starts whisper-cli without flashing a console window and
// puts it in its own process group so a canceled transcription can be killed
// without touching the app.
func whisperSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
