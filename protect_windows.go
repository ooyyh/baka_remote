//go:build windows

package main

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

func protect(input []byte) ([]byte, error)   { return crypt(input, true) }
func unprotect(input []byte) ([]byte, error) { return crypt(input, false) }

func crypt(input []byte, encrypt bool) ([]byte, error) {
	if len(input) == 0 {
		return nil, errors.New("empty data")
	}
	in := windows.DataBlob{Size: uint32(len(input)), Data: &input[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		var description *uint16
		err = windows.CryptUnprotectData(&in, &description, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
		if description != nil {
			windows.LocalFree(windows.Handle(unsafe.Pointer(description)))
		}
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
