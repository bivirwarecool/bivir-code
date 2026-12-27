//go:build !windows

package desktop

import (
	"errors"
	"os/exec"
	"runtime"
)

// OpenExternal opens a URL, file or folder with the user's default handler.
func OpenExternal(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	if err := cmd.Start(); err != nil {
		return errors.New("cannot open " + target + ": " + err.Error())
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// ShowMessage prints a message; non-Windows builds have no native dialog here.
func ShowMessage(title, text string, isError bool) {
	if isError {
		println(title + ": " + text)
	} else {
		println(title + ": " + text)
	}
}

func listDriveRoots() []browseDir {
	return []browseDir{{Name: "/", Path: "/"}}
}
