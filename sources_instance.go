package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func randomSourceID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func sourceInstance(s *settings) (string, error) {
	path := filepath.Join(s.folder("results"), ".instance")
	if raw, err := os.ReadFile(path); err == nil {
		return validSourceID(path, string(raw))
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	id, err := randomSourceID()
	if err != nil {
		return "", err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return "", readErr
		}
		return validSourceID(path, string(raw))
	}
	if err != nil {
		return "", err
	}
	if _, err = file.WriteString(id + "\n"); err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err == nil {
		err = syncFolder(filepath.Dir(path))
	}
	if err != nil {
		return "", err
	}
	return id, nil
}

func validSourceID(path, value string) (string, error) {
	value = strings.TrimSpace(value)
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != 16 || value != strings.ToLower(value) {
		return "", fmt.Errorf("invalid source instance in %s", path)
	}
	return value, nil
}
