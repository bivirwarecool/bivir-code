//go:build !windows

package desktop

import "errors"

// RunOptions carries everything the desktop window needs to start.
type RunOptions struct {
	Version string
	Root    string
	DataDir string
	Cfg     any
	Store   any
	Skills  any
	Mgr     any
	Debug   bool
}

// Run reports that the desktop window is only available on Windows.
func Run(opt RunOptions) error {
	return errors.New("desktop window is supported on Windows only")
}
