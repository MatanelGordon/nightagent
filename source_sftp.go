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

// sftpSourceFields are the fields of the kind "sftp". None is Secret, because
// none ever holds key material: key_file and key_env say where the key is.
//
// The kind is not registered yet: the source that reads and writes over the
// connection of source_sftp_conn.go is not written, and a kind that can be
// saved but not opened would stop every reload of the settings.
var sftpSourceFields = []sourceField{
	{Key: "host", Label: "Host", Help: "The name or address of the SFTP server.", Type: "text", Required: true, Default: ""},
	{Key: "port", Label: "Port", Help: "", Type: "number", Default: 22},
	{Key: "user", Label: "User", Help: "", Type: "text", Required: true, Default: ""},
	{Key: "path", Label: "Folder", Help: "The folder on the server that holds the prompts. Absolute.", Type: "text", Required: true, Default: ""},
	{Key: "host_key", Label: "Host key", Help: "The server's public key as one line, such as ssh-ed25519 AAAA…. NightAgent connects only to a server that shows this key.", Type: "text", Required: true, Default: ""},
	{Key: "key_file", Label: "Private key file", Help: "A file on this machine. NightAgent reads it when it connects and never stores its content.", Type: "path", Default: ""},
	{Key: "key_env", Label: "Private key variable", Help: "The name of an environment variable that holds the key.", Type: "text", Default: ""},
	{Key: "outputs", Label: "Answers folder", Help: "The folder below the prompts folder for copies of the answers. Leave it empty to copy nothing.", Type: "text", Default: ""},
}

// checkSFTPSource checks the fields without opening a connection or reading
// the key. Its errors name the field and never quote a key or a variable.
func checkSFTPSource(config sourceConfig, _ *settings) error {
	_, err := sftpTargetOf(config)
	return err
}

// sftpTargetOf checks the fields and says what a connection needs.
func sftpTargetOf(config sourceConfig) (sftpTarget, error) {
	id := config.ID
	host := fieldText(config.Fields["host"])
	if host == "" || strings.ContainsAny(host, "/\\@ ") || sftpHasControl(host) {
		return sftpTarget{}, fmt.Errorf("sources.%s.host must be the name or address of a server", id)
	}
	port := 22
	if value, set := config.Fields["port"]; set && value != nil {
		number, ok := value.(int)
		if !ok || number < 1 || number > 65535 {
			return sftpTarget{}, fmt.Errorf("sources.%s.port must be from 1 to 65535", id)
		}
		port = number
	}
	user := fieldText(config.Fields["user"])
	if user == "" || sftpHasControl(user) {
		return sftpTarget{}, fmt.Errorf("sources.%s.user is required", id)
	}
	folder := fieldText(config.Fields["path"])
	if !path.IsAbs(folder) || path.Clean(folder) != folder || strings.Contains(folder, "\\") || sftpHasControl(folder) {
		return sftpTarget{}, fmt.Errorf("sources.%s.path must be an absolute folder without . or .. parts or a slash at the end", id)
	}
	if outputs := fieldText(config.Fields["outputs"]); outputs != "" {
		for _, part := range strings.Split(strings.TrimSuffix(outputs, "/"), "/") {
			if sftpName(part) != nil {
				return sftpTarget{}, fmt.Errorf("sources.%s.outputs must be a folder below sources.%s.path, without . or .. parts", id, id)
			}
		}
	}
	hostKey, err := sftpHostKey(id, fieldText(config.Fields["host_key"]))
	if err != nil {
		return sftpTarget{}, err
	}
	keyFile, keyEnv := fieldText(config.Fields["key_file"]), fieldText(config.Fields["key_env"])
	if (keyFile == "") == (keyEnv == "") {
		return sftpTarget{}, fmt.Errorf("sources.%s: set exactly one of key_file and key_env", id)
	}
	if keyEnv != "" && !sftpKeyEnvPattern.MatchString(keyEnv) {
		return sftpTarget{}, fmt.Errorf("sources.%s.key_env must match %s", id, sftpKeyEnvPattern)
	}
	return sftpTarget{
		ID: id, Address: net.JoinHostPort(host, strconv.Itoa(port)), User: user,
		HostKey: hostKey, KeyFile: keyFile, KeyEnv: keyEnv, Timeout: config.Timeout,
	}, nil
}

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
