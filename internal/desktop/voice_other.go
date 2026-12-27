//go:build !windows

package desktop

import (
	"errors"

	"bivir.local/code/internal/config"
)

// voiceManager is a stub on non-Windows builds: microphone capture and the
// Windows speech helper are only available on Windows.
type voiceManager struct {
	push func(v any)
	cfg  *config.Store
}

func newVoiceManager(push func(v any), cfg *config.Store, dataDir string) *voiceManager {
	return &voiceManager{push: push, cfg: cfg}
}

func (m *voiceManager) Start(culture string) error {
	return errors.New("голосовой ввод доступен только в Windows")
}

func (m *voiceManager) Stop()        {}
func (m *voiceManager) Active() bool { return false }
func (m *voiceManager) Close()       {}
