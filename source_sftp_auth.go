package main

import (
	"context"
	"fmt"
	"time"

	"golang.org/x/crypto/ssh"
)

// The two ways an SFTP source signs in (the field auth).
const (
	sftpAuthKey      = "key"
	sftpAuthPassword = "password"
	// sftpPasswordLimit is the longest password the settings accept, in bytes.
	sftpPasswordLimit = 1024
)

// sftpAuth is the checked sign-in of a source: a key by its place, or a password.
type sftpAuth struct {
	method, keyFile, keyEnv, password string
}

// sftpAuthOf checks the fields auth, key_file, key_env and password against
// each other. Its errors name the field and never repeat a value. An absent
// auth means a key, as before the field existed.
func sftpAuthOf(config sourceConfig) (sftpAuth, error) {
	id := config.ID
	method := sftpAuthKey
	if value, set := config.Fields["auth"]; set && value != nil {
		text, ok := value.(string)
		if !ok || text != sftpAuthKey && text != sftpAuthPassword {
			return sftpAuth{}, fmt.Errorf("sources.%s.auth must be key or password", id)
		}
		method = text
	}
	keyFile, keyEnv := fieldText(config.Fields["key_file"]), fieldText(config.Fields["key_env"])
	password, isText := config.Fields["password"].(string)
	if value, set := config.Fields["password"]; set && value != nil && !isText {
		return sftpAuth{}, fmt.Errorf("sources.%s.password must be text", id)
	}
	if method == sftpAuthPassword {
		if keyFile != "" || keyEnv != "" {
			return sftpAuth{}, fmt.Errorf("sources.%s.key_file and key_env must be empty when auth is password", id)
		}
		if err := sftpPasswordField(id, password); err != nil {
			return sftpAuth{}, err
		}
		return sftpAuth{method: method, password: password}, nil
	}
	switch {
	case password != "":
		return sftpAuth{}, fmt.Errorf("sources.%s.password must be empty when auth is key", id)
	case keyFile == "" && keyEnv == "":
		return sftpAuth{}, fmt.Errorf("sources.%s.key_file or key_env must be set", id)
	case keyFile != "" && keyEnv != "":
		return sftpAuth{}, fmt.Errorf("sources.%s.key_file and key_env cannot both be set", id)
	}
	if err := sftpKeyFileField(id, keyFile, nil); err != nil {
		return sftpAuth{}, err
	}
	if keyEnv != "" && !sftpKeyEnvPattern.MatchString(keyEnv) {
		return sftpAuth{}, fmt.Errorf("sources.%s.key_env must match %s", id, sftpKeyEnvPattern)
	}
	return sftpAuth{method: method, keyFile: keyFile, keyEnv: keyEnv}, nil
}

// sftpPasswordField checks a password without ever repeating it.
func sftpPasswordField(id, password string) error {
	switch {
	case password == "":
		return fmt.Errorf("sources.%s.password is required when auth is password", id)
	case len(password) > sftpPasswordLimit || sftpHasControl(password):
		return fmt.Errorf("sources.%s.password must be from 1 to %d bytes without control characters", id, sftpPasswordLimit)
	}
	return nil
}

// sftpNumbersOf checks the pool sizes and the refresh interval. An absent
// field means its default; a value outside its bounds is refused, never cut
// to the nearest allowed one.
func sftpNumbersOf(config sourceConfig) error {
	for _, size := range []struct {
		key      string
		min, max int
	}{
		{"read_connections", sftpPoolReadMin, sftpPoolReadMax},
		{"write_connections", sftpPoolWriteMin, sftpPoolWriteMax},
	} {
		value, set := config.Fields[size.key]
		if !set || value == nil {
			continue
		}
		if number, ok := value.(int); !ok || number < size.min || number > size.max {
			return fmt.Errorf("sources.%s.%s must be from %d to %d", config.ID, size.key, size.min, size.max)
		}
	}
	if value, set := config.Fields["refresh_interval"]; set && value != nil {
		// The settings hold a duration; a source that a test builds may hold its text.
		refresh, ok := value.(time.Duration)
		if text, isText := value.(string); isText {
			parsed, err := time.ParseDuration(text)
			refresh, ok = parsed, err == nil
		}
		if !ok || refresh < 10*time.Second || refresh > time.Hour {
			return fmt.Errorf("sources.%s.refresh_interval must be from 10s to 1h", config.ID)
		}
	}
	return nil
}

// sftpAuthMethods says how one connection signs in: with the private key, read
// within the time of ctx, or with the password. A password is offered once
// per connection (ssh.Password does not ask again), and nothing else is tried
// after it: no keyboard-interactive and no key.
func sftpAuthMethods(ctx context.Context, target sftpTarget) ([]ssh.AuthMethod, error) {
	switch target.Auth {
	case "", sftpAuthKey:
		if target.Password != "" {
			return nil, fmt.Errorf("sources.%s.password must be empty when auth is key", target.ID)
		}
		signer, err := sftpSignerIn(ctx, target)
		if err != nil {
			return nil, err
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	case sftpAuthPassword:
		if target.KeyFile != "" || target.KeyEnv != "" {
			return nil, fmt.Errorf("sources.%s.key_file and key_env must be empty when auth is password", target.ID)
		}
		if err := sftpPasswordField(target.ID, target.Password); err != nil {
			return nil, err
		}
		return []ssh.AuthMethod{ssh.Password(target.Password)}, nil
	}
	return nil, fmt.Errorf("sources.%s.auth must be key or password", target.ID)
}

// sftpSignInError is a sign-in that did not succeed after the server proved
// its host key. It is errSFTPSignIn for errors.Is and keeps the text of its cause.
type sftpSignInError struct{ err error }

func (e sftpSignInError) Error() string   { return e.err.Error() }
func (e sftpSignInError) Unwrap() []error { return []error{errSFTPSignIn, e.err} }

// String prints a target without its password, so that %v, %+v and %s of a
// target can never put it into an error, a log record or a test failure.
func (t sftpTarget) String() string {
	hostKey := "none"
	if t.HostKey != nil {
		hostKey = ssh.FingerprintSHA256(t.HostKey)
	}
	password := "none"
	if t.Password != "" {
		password = "set"
	}
	return fmt.Sprintf("sftpTarget{ID:%s Address:%s User:%s HostKey:%s Auth:%s KeyFile:%s KeyEnv:%s Password:%s Timeout:%s}",
		t.ID, t.Address, t.User, hostKey, t.Auth, t.KeyFile, t.KeyEnv, password, t.Timeout)
}

// GoString does the same for %#v.
func (t sftpTarget) GoString() string { return t.String() }
