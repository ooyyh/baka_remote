//go:build !windows

package main

import "errors"

func openRDP(string) error { return errors.New("Windows 远程桌面仅支持 Windows") }
