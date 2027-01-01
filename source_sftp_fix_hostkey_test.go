package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// fixHostSigner makes a host key of a test server.
func fixHostSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	signer, err := ssh.NewSignerFromKey(private)
	must(t, err)
	return signer
}

// fixHostCertificate signs a host certificate for the key of host.
func fixHostCertificate(t *testing.T, host ssh.Signer) ssh.Signer {
	t.Helper()
	certificate := &ssh.Certificate{
		Key: host.PublicKey(), CertType: ssh.HostCert,
		ValidPrincipals: []string{"127.0.0.1"}, ValidBefore: ssh.CertTimeInfinity,
	}
	must(t, certificate.SignCert(rand.Reader, fixHostSigner(t)))
	signer, err := ssh.NewCertSigner(certificate, host)
	must(t, err)
	return signer
}

// fixHostKeyServer is an SSH server that shows the given host keys and lets
// nobody sign in. It returns its host and port.
func fixHostKeyServer(t *testing.T, hostKeys ...ssh.Signer) (string, int) {
	t.Helper()
	config := &ssh.ServerConfig{
		PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			return nil, errors.New("nobody signs in here")
		},
	}
	for _, key := range hostKeys {
		config.AddHostKey(key)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	var serving sync.WaitGroup
	serving.Add(1)
	go func() {
		defer serving.Done()
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			serving.Add(1)
			go func() {
				defer serving.Done()
				defer func() { _ = raw.Close() }()
				if err := raw.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
					return
				}
				if conn, _, _, err := ssh.NewServerConn(raw, config); err == nil {
					_ = conn.Close()
				}
			}()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		serving.Wait()
	})
	host, portText, err := net.SplitHostPort(listener.Addr().String())
	must(t, err)
	port, err := strconv.Atoi(portText)
	must(t, err)
	return host, port
}

// TestSFTPFixHostKeyFetchShowsThePlainKey: a server that has a host
// certificate and the key under it is asked for the key: the fingerprint is
// the one ssh-keygen prints, and the saved line is no certificate.
func TestSFTPFixHostKeyFetchShowsThePlainKey(t *testing.T) {
	host := fixHostSigner(t)
	// The certificate first: the order of the server must not decide.
	name, port := fixHostKeyServer(t, fixHostCertificate(t, host), host)
	fetched, err := sftpFetchHostKey(context.Background(), name, port)
	if err != nil {
		t.Fatal(err)
	}
	if fetched.Type != ssh.KeyAlgoED25519 || fetched.Fingerprint != ssh.FingerprintSHA256(host.PublicKey()) {
		t.Fatalf("the fetch showed %s %s, want the plain key %s", fetched.Type, fetched.Fingerprint, ssh.FingerprintSHA256(host.PublicKey()))
	}
	if want := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(host.PublicKey()))); fetched.HostKey != want {
		t.Fatalf("host_key = %q, want the plain key", fetched.HostKey)
	}
	// The fetched key is one that a connect asks for.
	pinned, err := sftpHostKey("vault", fetched.HostKey)
	must(t, err)
	for _, algorithm := range sftpHostKeyAlgorithms(pinned) {
		if !slices.Contains(sftpFetchHostKeyAlgorithms(), algorithm) {
			t.Fatalf("a connect asks for %s, which the fetch does not", algorithm)
		}
	}
}

// TestSFTPFixHostKeyFetchRefusesACertificateOnly: a server that has nothing
// but a host certificate gets a fixed 502 and no key to accept.
func TestSFTPFixHostKeyFetchRefusesACertificateOnly(t *testing.T) {
	certificate := fixHostCertificate(t, fixHostSigner(t))
	name, port := fixHostKeyServer(t, certificate)
	if fetched, err := sftpFetchHostKey(context.Background(), name, port); err == nil {
		t.Fatalf("the fetch showed a certificate as the host key: %s %s", fetched.Type, fetched.Fingerprint)
	}
	e := sourcesAPIEngine(t, "")
	body := `{"host":"` + name + `","port":` + strconv.Itoa(port) + `}`
	status, _, answer, raw := sourceRequest(t, e, http.MethodPost, "/api/sources/host-key", body, "")
	if status != http.StatusBadGateway {
		t.Fatalf("the fetch answered %d: %s", status, raw)
	}
	if _, has := answer["host_key"]; has || strings.Contains(raw, "cert-v01") || strings.Contains(raw, ssh.FingerprintSHA256(certificate.PublicKey())) {
		t.Fatalf("the answer holds a part of the certificate: %s", raw)
	}
}

// TestSFTPFixHostKeyTypes: the fetch asks for plain keys only, for each type a
// connect compares, and a certificate that is shown anyway is refused.
func TestSFTPFixHostKeyTypes(t *testing.T) {
	asked := sftpFetchHostKeyAlgorithms()
	for _, algorithm := range asked {
		if strings.Contains(algorithm, "cert") || algorithm == ssh.KeyAlgoRSA {
			t.Errorf("the fetch asks for %s", algorithm)
		}
	}
	for _, want := range []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256} {
		if !slices.Contains(asked, want) {
			t.Errorf("the fetch does not ask for %s", want)
		}
	}
	ecdsaKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	must(t, err)
	ecdsaSigner, err := ssh.NewSignerFromKey(ecdsaKey)
	must(t, err)
	for _, key := range []ssh.PublicKey{fixHostSigner(t).PublicKey(), ecdsaSigner.PublicKey()} {
		if err := sftpPlainHostKey(key); err != nil {
			t.Errorf("a plain %s key is refused: %v", key.Type(), err)
		}
		for _, algorithm := range sftpHostKeyAlgorithms(key) {
			if !slices.Contains(asked, algorithm) {
				t.Errorf("a connect with a %s key asks for %s, which the fetch does not", key.Type(), algorithm)
			}
		}
	}
	if err := sftpPlainHostKey(fixHostCertificate(t, fixHostSigner(t)).PublicKey()); !errors.Is(err, errSFTPHostCertificate) {
		t.Errorf("a certificate as the host key gives %v", err)
	}
}
