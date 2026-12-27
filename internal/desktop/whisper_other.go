//go:build !windows

package desktop

import "syscall"

// whisperSysProcAttr has no special flags outside Windows; the embedded
// runtime is Windows-only and transcription falls back to the cloud provider.
func whisperSysProcAttr() *syscall.SysProcAttr { return nil }
