package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Where the secret values come from: the settings, the environment and the
// env of Claude's settings (section 6.7 of the specification).

// settingSecrets are the secret values of the settings that are long enough.
func settingSecrets(s *settings) []string {
	var values []string
	for _, key := range [][2]string{{"report", "token"}, {"server", "password"}} {
		if secret := s.str(key[0], key[1]); len(secret) >= minSettingSecret {
			values = append(values, secret)
		}
	}
	// Also when the built-in model has no URL and is in no list.
	values = append(values, extraHeaderSecrets(s.values["report"]["extra_headers"].(map[string]string), false)...)
	for _, config := range s.sourceList() {
		kind, ok := sourceKindNamed(config.Kind)
		if !ok {
			continue
		}
		for _, field := range kind.Fields {
			if !field.Secret {
				continue
			}
			if secret, ok := config.Fields[field.Key].(string); ok && len(secret) >= minSettingSecret {
				values = append(values, secret)
			}
		}
	}
	for _, model := range s.modelList() {
		if written, decoded, ok := modelURLCredential(model.URL); ok {
			if len(written) >= minSettingSecret {
				values = append(values, written)
			}
			if len(decoded) >= minSettingSecret {
				values = append(values, decoded)
			}
		}
		if model.ID != defaultModelID {
			values = append(values, extraHeaderSecrets(model.ExtraHeaders, false)...)
		}
		if model.ID != defaultModelID && len(model.Token) >= minSettingSecret {
			values = append(values, model.Token)
		}
	}
	return values
}

// secretName is the name of a variable that holds a secret: one of these
// words of its name between _, - or ., or a name that ends in PASSWORD,
// PASSWD, TOKEN or SECRET, as PGPASSWORD does. It is narrower than secretKey,
// which the Claude settings merge keeps, so that GIT_AUTHOR_NAME,
// SSH_AUTH_SOCK or XAUTHORITY, whose values are everywhere in the log, are not
// taken for secrets. SESSION counts only as the last word, so that
// DBUS_SESSION_BUS_ADDRESS does not.
var secretName = regexp.MustCompile(`(?i)(?:^|[_.-])(?:TOKENS?|SECRETS?|PASSWORDS?|PASSWD|PASSPHRASE|CREDENTIALS?|COOKIES?|APIKEY|(?:API|PRIVATE|ACCESS|SECRET|SESSION)[_.-]KEY)(?:[_.-]|$)|(?:^|[_.-])SESSION$|(?:PASSWORD|PASSWD|TOKEN|SECRET)$`)

// secretEnviron is the environment that is searched for secrets: the
// process's own. The log reads it when it is made and at each open and
// configure, because -environment sets variables just before the log opens and
// nothing changes them later; its scrubbers use what was read then.
// rereadEnviron makes every scrubber read it again. Tests set both, so that
// they see what they set with t.Setenv and nothing of whoever runs them.
var (
	secretEnviron = os.Environ
	rereadEnviron = false
)

// environmentSecrets are the values of the variables of an environment whose
// names look secret.
func environmentSecrets(environ []string) []string {
	var values []string
	for _, entry := range environ {
		name, value, _ := strings.Cut(entry, "=")
		if secretName.MatchString(name) && len(value) >= minEnvironmentSecret {
			values = append(values, value)
		}
	}
	return values
}

// claudeSecretFiles are the Claude settings whose env is searched for
// secrets: the managed ones and the service account's. Tests set it.
var claudeSecretFiles = func() []string {
	paths := []string{managedSettings}
	if target, err := settingsTarget(""); err == nil {
		paths = append(paths, target)
	}
	return paths
}

// readClaude reads the values in env of Claude's settings whose names look
// secret, and the size and time of each file before it was read. A file that
// cannot be read has none.
func readClaude() (values []string, stamp string) {
	paths := claudeSecretFiles()
	stamp = claudeStamp(paths)
	for _, path := range paths {
		file, err := loadClaudeSettings(path)
		if err != nil {
			continue
		}
		variables, _ := file.tree["env"].(map[string]any)
		for name, value := range variables {
			if text, ok := value.(string); ok && secretName.MatchString(name) && len(text) >= minEnvironmentSecret {
				values = append(values, text)
			}
		}
	}
	return values, stamp
}

// claudeStamp is the size and time of each file, which tick compares to see
// whether Claude's settings changed since their secrets were read.
func claudeStamp(paths []string) string {
	var b strings.Builder
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			fmt.Fprintf(&b, "%s -\n", path)
			continue
		}
		fmt.Fprintf(&b, "%s %d %d\n", path, info.Size(), info.ModTime().UnixNano())
	}
	return b.String()
}
