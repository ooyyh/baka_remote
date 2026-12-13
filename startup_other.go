//go:build !windows

package main

import "errors"

func applyStartup(bool) error { return errors.New("开机启动设置目前支持 Windows") }
