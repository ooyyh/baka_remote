//go:build !windows || !amd64

package main

import "errors"

func desktopSupported() bool { return false }
func applyDesktopInput(DesktopInput) error {
	return errors.New("内置远程桌面键鼠控制目前支持 Windows")
}
