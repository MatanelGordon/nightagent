package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	syncatomic "sync/atomic"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// The private key of an SFTP source is read when a connection opens and is
// kept nowhere: not in the settings, not in an error and not in a log.
const sftpKeyFileLimit = 64 << 10

var sftpKeyEnvPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

var (
	errSFTPHostKey    = errors.New("the server showed another host key than the saved one")
	errSFTPKeyRead    = errors.New("the private key file cannot be read")
	errSFTPKeyLarge   = errors.New("the private key file is larger than 64 KiB")
	errSFTPKeyUnset   = errors.New("the variable is not set")
	errSFTPKeyInvalid = errors.New("this is not a private key that NightAgent can use")
	errSFTPPassphrase = errors.New("the private key needs a passphrase, which is not supported")
)

// sftpTarget is what one connection needs. It holds where the key is, never the key.
type sftpTarget struct {
	ID      string
	Address string
	User    string
	HostKey ssh.PublicKey
	KeyFile string
	KeyEnv  string
	Timeout time.Duration
}

type sftpConn struct {
	*sftp.Client
	transport *ssh.Client
	stop      func() bool
}

func (c *sftpConn) Close() error {
	c.stop()
	err := c.Client.Close()
	if closeErr := c.transport.Close(); err == nil {
		err = closeErr
	}
	if errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// sftpHostKey parses the saved host key: one public key line and nothing else.
func sftpHostKey(id, line string) (ssh.PublicKey, error) {
	key, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil || len(bytes.TrimSpace(rest)) > 0 {
		return nil, fmt.Errorf("sources.%s.host_key must be one public key line, such as ssh-ed25519 AAAA…", id)
	}
	return key, nil
}

// sftpSigner reads the private key. Its errors name the field and the reason;
// no error of the parser is wrapped, because one could quote what it read.
func sftpSigner(id, keyFile, keyEnv string) (ssh.Signer, error) {
	if (keyFile == "") == (keyEnv == "") {
		return nil, fmt.Errorf("sources.%s: set exactly one of key_file and key_env", id)
	}
	field := "sources." + id + ".key_file"
	var raw []byte
	if keyFile != "" {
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

func sftpKeyFile(name string) ([]byte, error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, errSFTPKeyRead
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errSFTPKeyRead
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

// sftpHostKeyAlgorithms limits the handshake to the type of the saved key, so
// that a server cannot offer a key of another type instead.
func sftpHostKeyAlgorithms(key ssh.PublicKey) []string {
	if key.Type() == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	return []string{key.Type()}
}

// sftpConnect opens one connection for one group of operations. The server
// must show the saved host key before NightAgent signs in, the only way to
// sign in is the private key, and the only thing opened is the sftp subsystem:
// no shell and no command. The dial, the handshake and the start of the
// subsystem end with the timeout, and the connection closes when ctx ends.
func sftpConnect(ctx context.Context, target sftpTarget) (*sftpConn, error) {
	if target.HostKey == nil {
		return nil, fmt.Errorf("sources.%s.host_key is required", target.ID)
	}
	signer, err := sftpSigner(target.ID, target.KeyFile, target.KeyEnv)
	if err != nil {
		return nil, err
	}
	pinned := ssh.FixedHostKey(target.HostKey)
	var refused syncatomic.Bool
	config := &ssh.ClientConfig{
		User: target.User,
		Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			if err := pinned(hostname, remote, key); err != nil {
				refused.Store(true)
				return errSFTPHostKey
			}
			return nil
		},
		HostKeyAlgorithms: sftpHostKeyAlgorithms(target.HostKey),
		Timeout:           target.Timeout,
	}
	opening, cancel := context.WithTimeout(ctx, target.Timeout)
	defer cancel()
	var dialer net.Dialer
	raw, err := dialer.DialContext(opening, "tcp", target.Address)
	if err != nil {
		return nil, fmt.Errorf("sources.%s: the server cannot be reached: %w", target.ID, err)
	}
	// The handshake takes no context, so the end of the time closes the socket.
	stopOpening := context.AfterFunc(opening, func() { _ = raw.Close() })
	conn, channels, requests, err := ssh.NewClientConn(raw, target.Address, config)
	if err != nil {
		stopOpening()
		_ = raw.Close()
		if refused.Load() {
			return nil, fmt.Errorf("sources.%s.host_key: %w", target.ID, errSFTPHostKey)
		}
		if opening.Err() != nil {
			return nil, fmt.Errorf("sources.%s: the server did not answer in time: %w", target.ID, opening.Err())
		}
		return nil, fmt.Errorf("sources.%s: sign in failed: %w", target.ID, err)
	}
	transport := ssh.NewClient(conn, channels, requests)
	client, err := sftp.NewClient(transport)
	if err != nil {
		stopOpening()
		_ = transport.Close()
		return nil, fmt.Errorf("sources.%s: the server did not start SFTP: %w", target.ID, err)
	}
	if !stopOpening() {
		_ = client.Close()
		_ = transport.Close()
		return nil, fmt.Errorf("sources.%s: the server did not answer in time: %w", target.ID, opening.Err())
	}
	stop := context.AfterFunc(ctx, func() { _ = transport.Close() })
	return &sftpConn{Client: client, transport: transport, stop: stop}, nil
}
