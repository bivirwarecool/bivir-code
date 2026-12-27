//go:build !windows

package main

import "os"

func attachConsole() (*os.File, bool) { return nil, false }
