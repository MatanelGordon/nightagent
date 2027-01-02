package main

import (
	"errors"
	"fmt"
	"net"
	"path"
	"strconv"
	"strings"
	"unicode"
)

// sftpSourceFields are the fields of the kind "sftp". Only password is Secret:
// key_file and key_env say where the private key is and never hold it.
// source_sftp_source.go registers the kind.
var sftpSourceFields = []sourceField{
	{Key: "host", Label: "Host", Help: "The name or address of the SFTP server.", Type: "text", Required: true, Default: ""},
	{Key: "port", Label: "Port", Help: "", Type: "number", Default: 22},
	{Key: "user", Label: "User", Help: "", Type: "text", Required: true, Default: ""},
	{Key: "path", Label: "Folder", Help: "Where the prompts are on the server, as a full path such as /prompts.", Type: "text", Required: true, Default: ""},
	{Key: "host_key", Label: "Host key", Help: "The server's public key as one line, such as ssh-ed25519 AAAA…. NightAgent connects only to a server that shows this key.", Type: "text", Required: true, Default: ""},
	{Key: "auth", Label: "Sign in with", Help: "Use key for a private key, or password for the password of the account.", Type: "choice", Choices: []string{sftpAuthKey, sftpAuthPassword}, Default: sftpAuthKey},
	{Key: "key_file", Label: "Private key file", Help: "A file on this machine. NightAgent reads it when it connects and never stores its content.", Type: "path", Default: ""},
	{Key: "key_env", Label: "Private key variable", Help: "The name of an environment variable that holds the key.", Type: "text", Default: ""},
	{Key: "password", Label: "Password", Help: "The secret that the account signs in with instead of a private key. A saved secret stays masked.", Type: "text", Secret: true, Default: ""},
	{Key: "outputs", Label: "Answers folder", Help: "Leave it empty. An SFTP source is read only for now and copies no answers.", Type: "text", Default: ""},
	{Key: "read_connections", Label: "Read connections", Help: "How many connections to the server read prompts at the same time, from 1 to 8.", Type: "number", Default: sftpPoolReadDefault},
	{Key: "write_connections", Label: "Write connections", Help: "How many connections to the server are kept for writing, from 1 to 4. None is used while the source is read only.", Type: "number", Default: sftpPoolWriteDefault},
	{Key: "refresh_interval", Label: "Refresh interval", Help: "How long the list of waiting prompts is kept before it is read again, from 10s to 1h.", Type: "duration", Default: "1m"},
}

// sftpUserLimit is the longest account name the settings accept.
const sftpUserLimit = 64

// checkSFTPSource checks the fields without opening a connection or reading
// the key. Its errors name the field and never quote a key or a variable.
func checkSFTPSource(config sourceConfig, s *settings) error {
	if _, err := sftpTargetOf(config); err != nil {
		return err
	}
	if err := sftpKeyFileField(config.ID, fieldText(config.Fields["key_file"]), s); err != nil {
		return err
	}
	if err := sftpNumbersOf(config); err != nil {
		return err
	}
	// The source only reads for now: it has no claim on the server, so two
	// NightAgents could take the same prompt, and it has no safe way yet to
	// replace an answer. The settings say so instead of doing half of it.
	if !config.ReadOnly {
		return fmt.Errorf("sources.%s.read_only must be true: an SFTP source only reads prompts for now. It takes no claim on the server, moves no prompt and writes no answer", config.ID)
	}
	if fieldText(config.Fields["outputs"]) != "" {
		return fmt.Errorf("sources.%s.outputs must be empty: an SFTP source is read only for now and copies no answers", config.ID)
	}
	return nil
}

// sftpTargetOf checks the fields and says what a connection needs.
func sftpTargetOf(config sourceConfig) (sftpTarget, error) {
	id := config.ID
	host := fieldText(config.Fields["host"])
	if !sftpHostValid(host) {
		return sftpTarget{}, fmt.Errorf("sources.%s.host must be the name or address of a server", id)
	}
	port := 22
	if value, set := config.Fields["port"]; set && value != nil {
		number, ok := value.(int)
		if !ok || !sftpPortValid(number) {
			return sftpTarget{}, fmt.Errorf("sources.%s.port must be from 1 to 65535", id)
		}
		port = number
	}
	user := fieldText(config.Fields["user"])
	if user == "" {
		return sftpTarget{}, fmt.Errorf("sources.%s.user is required", id)
	}
	// A key pasted into the wrong field must not be saved, shown or sent to
	// the server as a name, so the error never repeats the value.
	if len(user) > sftpUserLimit || strings.ContainsFunc(user, unicode.IsSpace) || sftpHasControl(user) || strings.Contains(user, "PRIVATE KEY") {
		return sftpTarget{}, fmt.Errorf("sources.%s.user must be one account name of at most %d bytes, without spaces", id, sftpUserLimit)
	}
	folder := fieldText(config.Fields["path"])
	if !path.IsAbs(folder) || path.Clean(folder) != folder || strings.Contains(folder, "\\") || sftpHasControl(folder) {
		return sftpTarget{}, fmt.Errorf("sources.%s.path must be an absolute folder without . or .. parts or a slash at the end", id)
	}
	hostKey, err := sftpHostKey(id, fieldText(config.Fields["host_key"]))
	if err != nil {
		return sftpTarget{}, err
	}
	auth, err := sftpAuthOf(config)
	if err != nil {
		return sftpTarget{}, err
	}
	return sftpTarget{
		ID: id, Address: net.JoinHostPort(host, strconv.Itoa(port)), User: user,
		HostKey: hostKey, Auth: auth.method, KeyFile: auth.keyFile, KeyEnv: auth.keyEnv, Password: auth.password, Timeout: config.Timeout,
	}, nil
}

// sftpHostValid says whether a text can be the name or address of a server:
// not empty, and no path, account, space or control character in it.
func sftpHostValid(host string) bool {
	return host != "" && !strings.ContainsAny(host, "/\\@ ") && !sftpHasControl(host)
}

func sftpPortValid(port int) bool { return port >= 1 && port <= 65535 }

func sftpHasControl(text string) bool {
	return strings.IndexFunc(text, unicode.IsControl) >= 0
}

// sftpName says whether a name from the server or from the API is one path
// element that NightAgent uses: not empty, no slash of either kind, no "..",
// no dot at the start and no control character.
func sftpName(name string) error {
	switch {
	case name == "":
		return errors.New("the name is empty")
	case strings.ContainsAny(name, "/\\"):
		return errors.New("the name has a slash")
	case name == ".." || strings.HasPrefix(name, "."):
		return errors.New("the name starts with a dot")
	case sftpHasControl(name):
		return errors.New("the name has a control character")
	}
	return nil
}

// sftpRemotePath joins one name to the folder of the source. The result is
// always directly below the cleaned folder, or it is an error.
func sftpRemotePath(base, name string) (string, error) {
	if err := sftpName(name); err != nil {
		return "", wrongInput{fmt.Errorf("not a source file name: %w", err)}
	}
	base = path.Clean(base)
	if !path.IsAbs(base) {
		return "", errors.New("the folder of the source is not absolute")
	}
	joined := path.Join(base, name)
	if path.Dir(joined) != base || !strings.HasPrefix(joined, strings.TrimSuffix(base, "/")+"/") {
		return "", wrongInput{errors.New("not a source file name: it leaves the folder of the source")}
	}
	return joined, nil
}
