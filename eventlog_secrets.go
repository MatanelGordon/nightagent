package main

// The secrets that the log hides: those of the settings, kept from the start
// on, those of the environment, and those of Claude's settings, read again
// when that file changes.

// outsideSecrets are the secrets of the environment and of Claude's
// settings, read outside mu.
type outsideSecrets struct {
	env, claude []string
	claudeAt    string // the size and time of Claude's settings before they were read
}

// readOutside reads the environment and Claude's settings for secrets.
func (l *eventLog) readOutside() outsideSecrets {
	l.mu.Lock()
	environ := l.environ
	l.mu.Unlock()
	claude, at := readClaude()
	return outsideSecrets{env: environmentSecrets(environ()), claude: claude, claudeAt: at}
}

// addSecrets keeps new secrets until the end of the process, and makes the
// scrubber of the records again. The caller holds mu.
func (l *eventLog) addSecrets(values []string) {
	for _, secret := range values {
		l.secrets[secret] = true
	}
	l.rebuild()
}

// rebuild makes the scrubbers of the records from the secrets. The caller
// holds mu.
func (l *eventLog) rebuild() {
	values := append(l.secretValues(), l.env...)
	l.hide = newScrubber(values)
	l.names = newScrubber(longValues(values))
}

// minNameSecret is the length from which a secret value is hidden in the
// names of a record: run, step and schedule. NightAgent makes or checks these
// names itself, so a shorter value of the settings is found there only by
// chance, as a password 1700 in the run 2026-12-18_1700, and hiding it would
// part these records from the run they belong to. Known forms of keys are
// hidden in names all the same.
const minNameSecret = minEnvironmentSecret

// longValues are the values from minNameSecret characters on.
func longValues(values []string) []string {
	var long []string
	for _, value := range values {
		if len(value) >= minNameSecret {
			long = append(long, value)
		}
	}
	return long
}

func (l *eventLog) secretValues() []string {
	values := make([]string, 0, len(l.secrets))
	for secret := range l.secrets {
		values = append(values, secret)
	}
	return values
}

// scrubber returns a new scrubber with the current and all earlier secrets.
// The environment is the one read at open or configure. more are values to hide too.
func (l *eventLog) scrubber(more ...string) *scrubber {
	l.mu.Lock()
	values := append(append(l.secretValues(), l.env...), more...)
	environ, reread := l.environ, l.reread
	l.mu.Unlock()
	if reread {
		values = append(values, environmentSecrets(environ())...)
	}
	return newScrubber(values)
}

// rereadClaude reads the secrets of Claude's settings again when a file
// changed since they were read, because claude-import and claude-setup write it
// while the service runs. Only size and time are compared, so a tick costs a
// stat of each file.
func (l *eventLog) rereadClaude() {
	at := claudeStamp(claudeSecretFiles())
	l.mu.Lock()
	same := l.state != logOpen || at == l.claudeAt
	l.mu.Unlock()
	if same {
		return
	}
	values, at := readClaude()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.claudeAt = at
	l.addSecrets(values)
}
