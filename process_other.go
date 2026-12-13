//go:build !windows

package main

import "os/exec"

func setHiddenWindow(*exec.Cmd) {}
