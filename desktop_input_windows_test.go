//go:build windows && amd64

package main

import (
	"testing"
	"unsafe"
)

func TestWindowsDesktopInputUsesNativeX64Sizes(t *testing.T) {
	if got := unsafe.Sizeof(winMouseInput{}); got != 40 {
		t.Fatalf("INPUT mouse size = %d, want 40", got)
	}
	if got := unsafe.Sizeof(winKeyboardInput{}); got != 40 {
		t.Fatalf("INPUT keyboard size = %d, want 40", got)
	}
}
