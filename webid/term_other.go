//go:build !linux && !darwin

package main

import "os"

// terminalWidth cannot measure the terminal here; callers use the default.
func terminalWidth(*os.File) int { return 0 }
