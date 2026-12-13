//go:build !windows

package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"

	"github.com/zalando/go-keyring"
)

const keyringService = "BakaRemote"
const keyringAccount = "settings-encryption-key"

func protect(input []byte) ([]byte, error) {
	key, err := getEncryptionKey()
	if err != nil {
		return nil, err
	}
	return protectWithKey(input, key)
}

func unprotect(input []byte) ([]byte, error) {
	key, err := getEncryptionKey()
	if err != nil {
		return nil, err
	}
	return unprotectWithKey(input, key)
}

func getEncryptionKey() ([]byte, error) {
	encoded, err := keyring.Get(keyringService, keyringAccount)
	if err == keyring.ErrNotFound {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := keyring.Set(keyringService, keyringAccount, base64.StdEncoding.EncodeToString(key)); err != nil {
			return nil, errors.New("OS credential store is unavailable; secure settings cannot be saved")
		}
		return key, nil
	}
	if err != nil {
		return nil, errors.New("OS credential store is unavailable; secure settings cannot be read")
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) != 32 {
		return nil, errors.New("invalid settings encryption key in OS credential store")
	}
	return key, nil
}
