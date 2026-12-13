//go:build windows

package main

import (
	"errors"
	"os/exec"
)

func openRDP(address string) error {
	cmd := exec.Command("mstsc.exe", "/v:"+address)
	setHiddenWindow(cmd)
	if err := cmd.Start(); err != nil {
		return errors.New("启动 Windows 远程桌面失败：" + err.Error())
	}
	return nil
}
