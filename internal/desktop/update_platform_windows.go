//go:build windows

package desktop

import (
	"os/exec"
	"syscall"
)

// updateInstallerArgs runs the Inno Setup installer silently, closing any
// running copies of the app and relaunching the new version when done.
var updateInstallerArgs = []string{
	"/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/CLOSEAPPLICATIONS", "/FORCECLOSEAPPLICATIONS", "/RELAUNCH=1",
}

// launchUpdateInstaller starts the downloaded installer without any window and
// without waiting for it: the app exits right after so files can be replaced.
func launchUpdateInstaller(path string) error {
	cmd := exec.Command(path, updateInstallerArgs...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}
