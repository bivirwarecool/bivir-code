//go:build !windows

package desktop

import "errors"

func launchUpdateInstaller(path string) error {
	return errors.New("автоматическая установка обновлений доступна только в Windows")
}
