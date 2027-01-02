package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"math/big"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// fixHostKeyLine is a public key line of a wire format that the test builds itself.
func fixHostKeyLine(name string, wire any) string {
	return name + " " + base64.StdEncoding.EncodeToString(ssh.Marshal(wire))
}

// TestSFTPSavedHostKeyTypes: a host key that is typed by hand must be of a
// type that the fetch of a host key asks for too. A certificate, and a type
// that no connect compares, is refused without repeating the line.
func TestSFTPSavedHostKeyTypes(t *testing.T) {
	line := func(key any) string {
		t.Helper()
		public, err := ssh.NewPublicKey(key)
		must(t, err)
		return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public)))
	}
	plain := map[string]string{"ed25519": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(fixHostSigner(t).PublicKey())))}
	for name, curve := range map[string]elliptic.Curve{"ecdsa 256": elliptic.P256(), "ecdsa 384": elliptic.P384(), "ecdsa 521": elliptic.P521()} {
		key, err := ecdsa.GenerateKey(curve, rand.Reader)
		must(t, err)
		plain[name] = line(&key.PublicKey)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	plain["rsa"] = line(&rsaKey.PublicKey)
	for name, text := range plain {
		if _, err := sftpHostKey("remote", text); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	refused := map[string]string{
		"ed25519 certificate": strings.TrimSpace(string(ssh.MarshalAuthorizedKey(fixHostCertificate(t, fixHostSigner(t)).PublicKey()))),
		"ed25519 of a security key": fixHostKeyLine("sk-ssh-ed25519@openssh.com", struct {
			Name        string
			Key         []byte
			Application string
		}{"sk-ssh-ed25519@openssh.com", make([]byte, 32), "ssh:"}),
	}
	const want = "sources.remote.host_key must be a plain host key of type Ed25519, ECDSA or RSA, not a certificate"
	for name, text := range refused {
		if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(text)); err != nil {
			t.Fatalf("%s: the line of the test is no key: %v", name, err)
		}
		if _, err := sftpHostKey("remote", text); err == nil || err.Error() != want {
			t.Errorf("%s: error = %v, want %q", name, err, want)
		}
	}
	// The SSH library does not know a DSA key any more, so that line is no key at all.
	number := func(bit int) *big.Int { return new(big.Int).SetBit(big.NewInt(1), bit, 1) }
	dsa := fixHostKeyLine("ssh-dss", struct {
		Name       string
		P, Q, G, Y *big.Int
	}{"ssh-dss", number(1023), number(159), big.NewInt(2), big.NewInt(3)})
	if _, err := sftpHostKey("remote", dsa); err == nil || !strings.HasPrefix(err.Error(), "sources.remote.host_key must be ") || strings.Contains(err.Error(), dsa) {
		t.Errorf("ssh-dss: error = %v", err)
	}
	config := sftpTestConfig(t)
	config.Fields["host_key"] = refused["ed25519 certificate"]
	if err := checkSFTPSource(config, nil); err == nil || err.Error() != want {
		t.Errorf("the settings with a certificate as the host key: error = %v", err)
	}
}
