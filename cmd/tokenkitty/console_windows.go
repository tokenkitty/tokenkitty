package main

import "syscall"

// detachConsole closes the console window Windows opens for the background
// service. Logs go to the --log-file instead.
func detachConsole() {
	_, _, _ = syscall.NewLazyDLL("kernel32.dll").NewProc("FreeConsole").Call()
}
