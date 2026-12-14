//go:build windows && amd64

package main

import (
	"errors"
	"image"
	"unsafe"

	"github.com/kbinani/screenshot"
	"github.com/lxn/win"
)

func desktopSupported() bool { return true }

type winMouseInput struct {
	Type    uint32
	Padding uint32
	Data    win.MOUSEINPUT
}

func sendWinMouseBatch(events ...winMouseInput) error {
	if len(events) == 0 {
		return nil
	}
	if win.SendInput(uint32(len(events)), unsafe.Pointer(&events[0]), int32(unsafe.Sizeof(winMouseInput{}))) != uint32(len(events)) {
		return errors.New("Windows SendInput failed")
	}
	return nil
}

type winKeyboardInput struct {
	Type uint32
	Data win.KEYBDINPUT
}

func sendWinMouse(flags uint32, x, y int32, data uint32) error {
	input := winMouseInput{Type: win.INPUT_MOUSE, Data: win.MOUSEINPUT{Dx: x, Dy: y, MouseData: data, DwFlags: flags}}
	if win.SendInput(1, unsafe.Pointer(&input), int32(unsafe.Sizeof(input))) != 1 {
		return errors.New("Windows SendInput failed")
	}
	return nil
}

func sendWinKeyboard(keyCode uint16, flags uint32) error {
	input := winKeyboardInput{Type: win.INPUT_KEYBOARD, Data: win.KEYBDINPUT{WVk: keyCode, DwFlags: flags}}
	if win.SendInput(1, unsafe.Pointer(&input), int32(unsafe.Sizeof(input))) != 1 {
		return errors.New("Windows SendInput failed")
	}
	return nil
}
func applyDesktopInput(input DesktopInput) error {
	if err := validateDesktopInput(input); err != nil {
		return err
	}
	if input.Type == "move" || input.Type == "click" {
		bounds := screenCaptureBounds()
		if bounds.Empty() {
			return errors.New("当前没有可用显示器")
		}
		if input.OriginX != bounds.Min.X || input.OriginY != bounds.Min.Y {
			return errors.New("屏幕坐标原点与当前显示器不匹配")
		}
		x, y := input.X, input.Y
		if bounds.Dx() != input.Width || bounds.Dy() != input.Height {
			x = x * bounds.Dx() / input.Width
			y = y * bounds.Dy() / input.Height
		}
		virtualWidth, virtualHeight := int(win.GetSystemMetrics(win.SM_CXVIRTUALSCREEN)), int(win.GetSystemMetrics(win.SM_CYVIRTUALSCREEN))
		virtualLeft, virtualTop := int(win.GetSystemMetrics(win.SM_XVIRTUALSCREEN)), int(win.GetSystemMetrics(win.SM_YVIRTUALSCREEN))
		if virtualWidth < 2 || virtualHeight < 2 {
			virtualLeft, virtualTop, virtualWidth, virtualHeight = bounds.Min.X, bounds.Min.Y, bounds.Dx(), bounds.Dy()
		}
		absoluteX := int32((input.OriginX + x - virtualLeft) * 65535 / max(1, virtualWidth-1))
		absoluteY := int32((input.OriginY + y - virtualTop) * 65535 / max(1, virtualHeight-1))
		if err := sendWinMouse(win.MOUSEEVENTF_MOVE|win.MOUSEEVENTF_ABSOLUTE|win.MOUSEEVENTF_VIRTUALDESK, absoluteX, absoluteY, 0); err != nil {
			return err
		}
	}
	switch input.Type {
	case "move":
		return nil
	case "click":
		var down, up uint32
		switch input.Button {
		case "left":
			down, up = win.MOUSEEVENTF_LEFTDOWN, win.MOUSEEVENTF_LEFTUP
		case "right":
			down, up = win.MOUSEEVENTF_RIGHTDOWN, win.MOUSEEVENTF_RIGHTUP
		case "middle":
			down, up = win.MOUSEEVENTF_MIDDLEDOWN, win.MOUSEEVENTF_MIDDLEUP
		}
		return sendWinMouseBatch(
			winMouseInput{Type: win.INPUT_MOUSE, Data: win.MOUSEINPUT{DwFlags: down}},
			winMouseInput{Type: win.INPUT_MOUSE, Data: win.MOUSEINPUT{DwFlags: up}},
		)
	case "key-down":
		return sendWinKeyboard(input.KeyCode, 0)
	case "key-up":
		return sendWinKeyboard(input.KeyCode, win.KEYEVENTF_KEYUP)
	case "scroll":
		return sendWinMouse(win.MOUSEEVENTF_WHEEL, 0, 0, uint32(int32(input.Delta)))
	default:
		return errors.New("unsupported desktop input")
	}
}

func screenCaptureBounds() image.Rectangle {
	if screenshot.NumActiveDisplays() == 0 {
		return image.Rectangle{}
	}
	return screenshot.GetDisplayBounds(0)
}
