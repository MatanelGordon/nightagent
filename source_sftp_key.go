package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/crypto/ssh"
)

// sftpKeyFileField checks the text of key_file without opening anything: a
// full, clean path of one line that is no key itself, and not in a folder that
// NightAgent writes. The error names the field and never repeats the value,
// because a key pasted into the field must not come back in an answer.
func sftpKeyFileField(id, keyFile string, s *settings) error {
	field := "sources." + id + ".key_file"
	switch {
	case keyFile == "":
		return nil
	case sftpHasControl(keyFile) || strings.Contains(keyFile, "PRIVATE KEY") || len(keyFile) > 4096:
		return errors.New(field + " must be the path of a file, not the key itself")
	case !filepath.IsAbs(keyFile) || filepath.Clean(keyFile) != keyFile:
		return errors.New(field + " must be a full path without . or .. parts")
	}
	if s == nil {
		return nil
	}
	resolved := resolvedPath(keyFile)
	for _, key := range checkedFolders {
		if folder := folderPath(s, key); folder != "" && containsFold(resolvedPath(folder), resolved) {
			return fmt.Errorf("%s must not be in folders.%s: NightAgent reads and writes there itself", field, key)
		}
	}
	return nil
}

// sftpSigner reads the private key. Its errors name the field and the reason;
// no error of the parser or of the system is wrapped, because one could quote
// what it read.
func sftpSigner(id, keyFile, keyEnv string) (ssh.Signer, error) {
	switch {
	case keyFile == "" && keyEnv == "":
		return nil, fmt.Errorf("sources.%s.key_file or key_env must be set", id)
	case keyFile != "" && keyEnv != "":
		return nil, fmt.Errorf("sources.%s.key_file and key_env cannot both be set", id)
	}
	field := "sources." + id + ".key_file"
	var raw []byte
	if keyFile != "" {
		if err := sftpKeyFileField(id, keyFile, nil); err != nil {
			return nil, err
		}
		var err error
		if raw, err = sftpKeyFile(keyFile); err != nil {
			return nil, fmt.Errorf("%s: %w", field, err)
		}
	} else {
		field = "sources." + id + ".key_env"
		if !sftpKeyEnvPattern.MatchString(keyEnv) {
			return nil, fmt.Errorf("%s must match %s", field, sftpKeyEnvPattern)
		}
		raw = []byte(os.Getenv(keyEnv))
		if len(raw) == 0 {
			return nil, fmt.Errorf("%s: %w", field, errSFTPKeyUnset)
		}
	}
	signer, err := ssh.ParsePrivateKey(raw)
	for i := range raw {
		raw[i] = 0
	}
	var locked *ssh.PassphraseMissingError
	if errors.As(err, &locked) {
		return nil, fmt.Errorf("%s: %w", field, errSFTPPassphrase)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", field, errSFTPKeyInvalid)
	}
	return signer, nil
}

// sftpSignerIn reads the key within the time of ctx. A file on a share that
// does not answer must not hold a connection attempt for longer.
func sftpSignerIn(ctx context.Context, target sftpTarget) (ssh.Signer, error) {
	type loaded struct {
		signer ssh.Signer
		err    error
	}
	done := make(chan loaded, 1)
	go func() {
		signer, err := sftpSigner(target.ID, target.KeyFile, target.KeyEnv)
		done <- loaded{signer, err}
	}()
	select {
	case result := <-done:
		return result.signer, result.err
	case <-ctx.Done():
		return nil, fmt.Errorf("sources.%s: the private key was not read in time: %w", target.ID, ctx.Err())
	}
}

// sftpKeyFile reads a key file of at most 64 KiB. The file is looked at before
// it is opened, is opened without waiting (a named pipe would wait for a
// writer), and the open file itself is checked: what is read is the regular
// file that was checked, also when the name changes meanwhile.
func sftpKeyFile(name string) ([]byte, error) {
	before, err := os.Stat(name)
	if err != nil || !before.Mode().IsRegular() {
		return nil, errSFTPKeyRead
	}
	if before.Size() > sftpKeyFileLimit {
		return nil, errSFTPKeyLarge
	}
	file, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errSFTPKeyRead
	}
	raw, err := sftpKeyOf(file)
	if closeErr := file.Close(); err == nil && closeErr != nil {
		for i := range raw {
			raw[i] = 0
		}
		return nil, errSFTPKeyRead
	}
	return raw, err
}

// sftpKeyOf reads the open key file after it checked the file itself.
func sftpKeyOf(file *os.File) ([]byte, error) {
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errSFTPKeyRead
	}
	if info.Size() > sftpKeyFileLimit {
		return nil, errSFTPKeyLarge
	}
	raw, err := io.ReadAll(io.LimitReader(file, sftpKeyFileLimit+1))
	if err != nil {
		return nil, errSFTPKeyRead
	}
	if len(raw) > sftpKeyFileLimit {
		return nil, errSFTPKeyLarge
	}
	return raw, nil
}
