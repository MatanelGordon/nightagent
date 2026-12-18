package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"
)

// claude-import gives the account that runs NightAgent what Claude already has
// in the operator's terminal: the settings.json values and the exported
// variables it needs to reach a provider inside a closed network. It only fills
// gaps, and it leaves a service with another gateway or sign-in alone.

type importOptions struct {
	target         string     // Claude settings file of the service account
	settingsFrom   string     // the operator's settings file, or "" when the service uses the same one
	envFrom        []string   // files with variables to read: env -0 output or NAME=value lines. The last one wins
	operatorClaude string     // a copy of the operator's claude command, or ""
	serviceEnv     string     // NAME=value lines the service sets outside envFile, or ""
	envFile        string     // systemd EnvironmentFile to extend
	onlyNew        bool       // copy nothing to a service that already has a connection
	commands       [][]string // how the service starts Claude
	dryRun         bool
	out            io.Writer
}

var (
	claudeVariable = regexp.MustCompile(`^(ANTHROPIC_\w+|CLAUDE_CODE_\w+|DISABLE_\w+|API_TIMEOUT_MS|NODE_EXTRA_CA_CERTS|NODE_TLS_REJECT_UNAUTHORIZED|NODE_USE_SYSTEM_CA|SSL_CERT_(FILE|DIR)|(HTTP|HTTPS|NO|ALL)_PROXY|(http|https|no|all)_proxy)$`)
	// Claude sets these for its own child processes. They describe one session.
	sessionVariable = regexp.MustCompile(`^CLAUDE_CODE_(ENTRYPOINT|SSE_PORT|SESSION_\w+|EXECPATH|CHILD_\w+)$`)
	cloudVariable   = regexp.MustCompile(`^(AWS|GOOGLE|GCLOUD|CLOUD_ML|AZURE)_\w+$`)
	variableName    = regexp.MustCompile(`^[A-Za-z_]\w*$`)
	proxyVariable   = regexp.MustCompile(`(?i)^\w+_PROXY$`)
)

// behavior names settings that change what Claude does, not how it connects.
// The operator's hooks or permission mode could stop a night run, and their
// files are often out of reach for the service account.
var behavior = []string{"hooks", "permissions", "statusLine", "subagentStatusLine", "outputStyle", "agent", "sandbox", "enabledPlugins", "extraKnownMarketplaces", "fileSuggestion"}

const importedHeader = "# Copied from the operator's shell by nightagent claude-import."

func runClaudeImport(s *settings, args []string) error {
	flags := flag.NewFlagSet("claude-import", flag.ContinueOnError)
	o := importOptions{out: os.Stdout}
	flags.StringVar(&o.settingsFrom, "settings-from", "", "Claude settings.json to copy missing values from")
	flags.Func("env-from", "file to copy missing variables from: env -0 output or NAME=value lines. Can be repeated, the last file wins", func(path string) error {
		o.envFrom = append(o.envFrom, path)
		return nil
	})
	flags.StringVar(&o.operatorClaude, "claude-from", "", "copy of the operator's claude command, to find a gateway that only a script sets")
	flags.StringVar(&o.serviceEnv, "service-env", "", "file with the NAME=value lines that the service sets outside the environment file")
	flags.StringVar(&o.envFile, "env-file", filepath.Join(filepath.Dir(s.file), "nightagent.env"), "service environment file to extend")
	flags.StringVar(&o.target, "settings", "", "Claude settings file to fill (default $CLAUDE_CONFIG_DIR/settings.json, else ~/.claude/settings.json)")
	flags.BoolVar(&o.onlyNew, "only-new", false, "copy nothing when the service already has a gateway, token, key helper or Claude wrapper of its own")
	flags.BoolVar(&o.dryRun, "dry-run", false, "name what would be copied without writing it")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || o.settingsFrom == "" && len(o.envFrom) == 0 {
		return errors.New("claude-import needs -settings-from PATH, -env-from PATH or both")
	}
	target, err := settingsTarget(o.target)
	if err != nil {
		return err
	}
	o.target, o.commands = target, harnessCommands(s)
	return claudeImport(o)
}

// alreadyOwn names the connection of the service that an import must not touch.
func alreadyOwn(o importOptions, service, operator claudeSources) []string {
	shared := o.settingsFrom == ""
	if shared {
		service.settings = nil // the operator's terminal uses the same file
	}
	if o.onlyNew {
		operator = claudeSources{}
	}
	own := service.ownConnection(operator)
	if !shared && signedIn(o.target) {
		own = append(own, "sign-in")
	}
	if part := commandConnection(o.commands); o.onlyNew && part != "" {
		own = append(own, part)
	}
	return own
}

func signedIn(target string) bool {
	_, err := os.Stat(filepath.Join(filepath.Dir(target), ".credentials.json"))
	return err == nil
}

// reportOwn says why nothing is copied, and what the service still lacks.
func reportOwn(o importOptions, service, operator claudeSources, own []string) {
	fmt.Fprintf(o.out, "  Nothing was copied: the service already has its own %s.\n", strings.Join(own, ", "))
	lacks := strings.Join(service.gaps(operator), ", ")
	if lacks == "" {
		return
	}
	fill := o
	fill.onlyNew = false
	switch {
	case !o.onlyNew || len(alreadyOwn(fill, service, operator)) > 0:
		fmt.Fprintf(o.out, "  It lacks what the operator has: %s.\n  If Claude needs any of it, add it by hand to %s or %s.\n", lacks, o.target, o.envFile)
	case commandConnection(o.commands) != "":
		fmt.Fprintf(o.out, "  Not set outside that command: %s.\n  If Claude does not work, add it with install.sh --import-claude, which wins over what the command sets.\n", lacks)
	default:
		fmt.Fprintf(o.out, "  It lacks what the operator has: %s.\n  If Claude needs any of it, add it with install.sh --import-claude.\n", lacks)
	}
}

// useful reduces what the operator has to what a new service can use, and names the rest.
func useful(o importOptions, service, operator, managed claudeSources) claudeSources {
	if !o.onlyNew {
		return operator
	}
	nothing := func(string) bool { return false }
	leave := func(reason string, kept claudeSources) claudeSources {
		copied := service.gaps(kept)
		left := slices.DeleteFunc(service.gaps(operator), func(name string) bool { return slices.Contains(copied, name) })
		if len(left) > 0 {
			fmt.Fprintf(o.out, "  Left out, because %s: %s. If Claude needs any of it, add it with install.sh --import-claude.\n", reason, strings.Join(left, ", "))
		}
		return kept
	}
	// A shared account can sign in by itself. A key in its profile may then belong to another tool.
	ownToken := claudeSources{settings: operator.settings}.connects(isCredential) || signedIn(o.target) && !operator.connects(isGateway)
	if o.settingsFrom == "" && ownToken {
		others := claudeSources{env: operator.env}.only(nothing, func(name string) bool { return !isCredential(name) })
		operator = leave("the account is signed in", claudeSources{settings: operator.settings, env: others.env})
	}
	// Without a connection to go with it, a model or token could change how the service works. A proxy or certificate helps.
	network := operator.only(nothing, func(name string) bool {
		return !strings.HasPrefix(name, "ANTHROPIC_") && !slices.Contains(connection, name)
	})
	if managed.connects(func(name string) bool { return !strings.HasSuffix(name, "_BASE_URL") }) {
		return leave("managed settings connect Claude", network)
	}
	if !operator.connects(anyPart) {
		return leave("the operator has no gateway, token or key helper", network)
	}
	return operator
}

func claudeImport(o importOptions) error {
	if len(o.commands) > 0 && otherHarness(o.commands[0]) {
		fmt.Fprintf(o.out, "  Nothing was copied: NightAgent runs %s, not Claude Code.\n", filepath.Base(o.commands[0][0]))
		return nil
	}
	operator, err := operatorClaude(o)
	if err != nil {
		return err
	}
	current, err := loadClaudeSettings(o.target)
	if errors.Is(err, fs.ErrPermission) {
		return unreadableSettings(o.target)
	}
	if err != nil {
		return err
	}
	service := claudeSources{settings: current.tree}
	if service.env, err = readVariables(false, o.serviceEnv, o.envFile); err != nil {
		return err
	}
	if o.settingsFrom == "" {
		operator.settings = current.tree
	}
	site, err := loadManagedSettings()
	if err != nil {
		fmt.Fprintf(o.out, "  Check: %v\n", err)
	}
	managed := claudeSources{settings: site}
	own := alreadyOwn(o, service, operator)
	everything := operator
	// Managed settings win over every account, so a copy of what they set has no effect.
	operator = operator.only(func(name string) bool { return managed.settings[name] == nil }, func(name string) bool { return !managed.has(name) })
	if len(own) > 0 {
		reportOwn(o, service, operator, own)
		return reportLeft(o, service, everything, managed)
	}
	operator = useful(o, service, operator, managed)
	fromSettings, err := importSettings(o, current, service, operator)
	if err != nil {
		return err
	}
	fromEnvironment, err := importEnvironment(o, service, operator)
	if err != nil {
		return err
	}
	if !fromSettings && !fromEnvironment {
		fmt.Fprintln(o.out, "  Nothing is missing.")
	}
	if o.dryRun {
		return nil
	}
	if err = reportLeft(o, service, everything, managed); err != nil {
		return err
	}
	if service.connects(anyPart) || operator.connects(anyPart) || managed.connects(anyPart) || signedIn(o.target) {
		return nil
	}
	return errors.New("found no gateway, token or key helper for Claude")
}

// reportLeft names what only a person can give the service: variables of a cloud provider, a gateway
// that hides in a script, and files out of reach.
func reportLeft(o importOptions, service, operator, managed claudeSources) error {
	cloud := slices.DeleteFunc(slices.Clone(operator.cloud), service.has)
	if len(cloud) > 0 && (service.connects(isCloudProvider) || !service.connects(anyPart)) {
		fmt.Fprintf(o.out, "  Not copied, add by hand to %s if Claude uses them: %s\n", o.envFile, strings.Join(cloud, ", "))
	}
	hasGateway := service.connects(isGateway) || operator.connects(isGateway) || managed.connects(isGateway)
	if text := readScript(o.operatorClaude); !hasGateway && commandConnection(o.commands) == "" && ownText.MatchString(text) && !isClaudeCode(o.operatorClaude, text) {
		fmt.Fprintf(o.out, "  Check: %s is a script that can set a gateway, and no gateway was found outside it. If it sets one, add that to %s.\n", operator.program, o.envFile)
	}
	return reportFiles(o)
}

// reportFiles names the certificates and key helper that the service cannot use.
func reportFiles(o importOptions) error {
	variables, err := readVariables(false, o.serviceEnv, o.envFile)
	if err != nil {
		return err
	}
	if _, problems := inspectClaudeSettings(o.target, func(name string) string {
		if value, ok := variables[name]; ok {
			return value
		}
		return os.Getenv(name)
	}); problems != nil {
		fmt.Fprintf(o.out, "  Check: %s\n", strings.ReplaceAll(problems.Error(), "\n", "\n  Check: "))
	}
	return nil
}

func operatorClaude(o importOptions) (claudeSources, error) {
	found := claudeSources{env: map[string]string{}}
	if o.settingsFrom != "" {
		source, err := loadClaudeSettings(o.settingsFrom)
		if err != nil {
			return found, fmt.Errorf("read the operator's settings: %w", err)
		}
		if !source.exists {
			return found, fmt.Errorf("%s does not exist", o.settingsFrom)
		}
		found.settings = source.tree
	}
	variables, err := readVariables(true, o.envFrom...)
	if err != nil {
		return found, err
	}
	found.program = variables["NIGHTAGENT_CLAUDE"] // install.sh adds it
	for name, value := range variables {
		// Another account's settings folder is private. The same account needs the folder it uses.
		wanted := claudeVariable.MatchString(name) && !sessionVariable.MatchString(name) || name == "CLAUDE_CONFIG_DIR" && o.settingsFrom == ""
		if value != "" && wanted {
			found.env[name] = value
		}
		if value != "" && cloudVariable.MatchString(name) {
			found.cloud = append(found.cloud, name)
		}
	}
	slices.Sort(found.cloud)
	if !found.connects(isCloudProvider) {
		found.cloud = nil // they belong to other tools
	}
	return found, nil
}

// readVariables merges files of NAME=value lines or env -0 output. The last file
// wins and a missing file is empty. exports accepts "export NAME=value", which
// login files may hold and systemd ignores.
func readVariables(exports bool, paths ...string) (map[string]string, error) {
	variables := map[string]string{}
	for _, path := range paths {
		if path == "" {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		lines, separator := true, "\n"
		if bytes.IndexByte(raw, 0) >= 0 {
			lines, separator = false, "\x00"
		}
		for _, entry := range strings.Split(string(raw), separator) {
			if lines && exports {
				entry = strings.TrimPrefix(strings.TrimSpace(entry), "export ")
			}
			name, value, ok := strings.Cut(entry, "=")
			if lines {
				name, value = strings.TrimSpace(name), unquote(strings.TrimSpace(value))
			}
			if ok && variableName.MatchString(name) {
				variables[name] = value
			}
		}
	}
	return variables, nil
}

func unquote(value string) string {
	if len(value) > 1 && value[0] == value[len(value)-1] && (value[0] == '"' || value[0] == '\'') {
		return value[1 : len(value)-1]
	}
	return value
}

// importSettings fills the env block name by name. Every other setting is copied
// whole or not at all, so a rule of the operator never outranks one of the service.
func importSettings(o importOptions, current claudeSettingsFile, service, operator claudeSources) (found bool, err error) {
	var copied, kept, left []string
	filled, env := withValue[map[string]any](service.settings, "env", nil), map[string]any{}
	for key, value := range operator.settings {
		if key == "env" {
			continue
		}
		if slices.Contains(behavior, key) {
			if o.settingsFrom != "" {
				left = append(left, key)
			}
			continue
		}
		if mine := filled[key]; mine == nil {
			filled[key] = value
			copied = append(copied, key)
		} else if !reflect.DeepEqual(mine, value) {
			kept = append(kept, key)
		}
	}
	serviceEnv, _ := service.settings["env"].(map[string]any)
	for name, value := range serviceEnv {
		env[name] = value
	}
	operatorEnv, _ := operator.settings["env"].(map[string]any)
	for name, value := range operatorEnv {
		if !service.has(name) {
			env[name] = value
			copied = append(copied, "env."+name)
		} else if mine, _ := service.value(name); mine != fmt.Sprint(value) {
			kept = append(kept, "env."+name)
		}
	}
	slices.Sort(copied)
	slices.Sort(kept)
	slices.Sort(left)
	if len(copied) > 0 && !o.dryRun {
		current.mode &= 0700 // a token may be in it now
		err = replaceClaudeSettings(current, append(encodeJSON(withValue(filled, "env", env), true), '\n'), o.out)
		if errors.Is(err, fs.ErrPermission) {
			return false, fmt.Errorf("%s cannot write %s, so nothing was copied. %s", accountName(), current.path, accessAdvice(current.path, accountName()))
		}
		if err != nil {
			return false, err
		}
	}
	if len(copied) > 0 {
		fmt.Fprintf(o.out, "  Copied to %s: %s\n", current.path, strings.Join(copied, ", "))
	}
	if len(kept) > 0 {
		fmt.Fprintf(o.out, "  Kept: %s\n", strings.Join(kept, ", "))
	}
	if len(left) > 0 {
		fmt.Fprintf(o.out, "  Left out, because they change what Claude does: %s\n", strings.Join(left, ", "))
	}
	return len(copied) > 0, nil
}

func importEnvironment(o importOptions, service, operator claudeSources) (found bool, err error) {
	var lines, names, unsafe []string
	for name, value := range operator.env {
		if service.has(name) {
			continue
		}
		// Single quotes mean the same to systemd and to a shell that sources the file.
		// systemd refuses the whole file when one value is not UTF-8.
		if strings.ContainsAny(value, "'\\\r\n") || !utf8.ValidString(value) {
			unsafe = append(unsafe, name)
			continue
		}
		names = append(names, name)
		lines = append(lines, name+"='"+value+"'")
	}
	slices.Sort(unsafe)
	slices.Sort(names)
	slices.Sort(lines)
	if len(unsafe) > 0 {
		fmt.Fprintf(o.out, "  Add by hand to %s, the value needs quoting: %s\n", o.envFile, strings.Join(unsafe, ", "))
	}
	if len(lines) == 0 {
		return len(unsafe) > 0, nil
	}
	shown := o.envFile
	defer func() {
		if err == nil {
			fmt.Fprintf(o.out, "  Copied to %s: %s\n", shown, strings.Join(names, ", "))
		}
	}()
	if o.dryRun {
		return true, nil
	}
	if target, err := filepath.EvalSymlinks(o.envFile); err == nil {
		o.envFile = target // a link stays one
	}
	current, err := os.ReadFile(o.envFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if len(current) > 0 && !bytes.HasSuffix(current, []byte("\n")) {
		current = append(slices.Clone(current), '\n')
	}
	added := importedHeader + "\n" + strings.Join(lines, "\n") + "\n"
	owner, err := ownerFor(o.envFile)
	if err != nil {
		return false, err
	}
	return true, atomicAs(o.envFile, append(slices.Clone(current), added...), newSettingsMode, owner)
}

// ownerFor is the owner of path, or of its nearest existing parent folder.
func ownerFor(path string) (*syscall.Stat_t, error) {
	for {
		info, err := os.Stat(path)
		if err == nil {
			owner, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				return nil, fmt.Errorf("read the owner of %s", path)
			}
			return owner, nil
		}
		if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(path) == path {
			return nil, err
		}
		path = filepath.Dir(path)
	}
}

// makeDirsAs creates dir and its missing parents for owner.
func makeDirsAs(dir string, mode os.FileMode, owner *syscall.Stat_t) error {
	if _, err := os.Stat(dir); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := makeDirsAs(filepath.Dir(dir), mode, owner); err != nil {
		return err
	}
	if err := os.Mkdir(dir, mode); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		return os.Lchown(dir, int(owner.Uid), int(owner.Gid))
	}
	return nil
}

func accountName() string {
	if current, err := user.Current(); err == nil {
		return current.Username
	}
	return "uid " + strconv.Itoa(os.Geteuid())
}

func unreadableSettings(target string) error {
	return fmt.Errorf("%s cannot read %s, so Claude ignores it. %s", accountName(), target, accessAdvice(target, accountName()))
}

// accessAdvice says how account gets to a file out of its reach. Only what root left in a folder of
// the account may change its owner. Any other file can be the one the operator's own Claude reads.
func accessAdvice(path, account string) string {
	me := uint32(os.Geteuid())
	for item := filepath.Clean(path); filepath.Dir(item) != item; item = filepath.Dir(item) {
		info, err := os.Lstat(item)
		folder, folderErr := os.Stat(filepath.Dir(item))
		if err != nil || folderErr != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		owner, mine := ownerOf(info), ownerOf(folder) == me
		if owner == me && info.Mode()&0600 != 0600 {
			return "Fix: sudo chmod u+rwX " + item
		}
		if owner == 0 && mine {
			return fmt.Sprintf("Fix: sudo chown -R %s %s", account, item)
		}
	}
	return fmt.Sprintf("Give %s access to it, or run the service as the account that uses it with install.sh --user.", account)
}

func ownerOf(info os.FileInfo) uint32 {
	if owner, ok := info.Sys().(*syscall.Stat_t); ok {
		return owner.Uid
	}
	return math.MaxUint32
}

// setEnvironment sets the variables in a systemd environment file for this process.
func setEnvironment(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	variables, err := readVariables(false, path)
	for name, value := range variables {
		err = errors.Join(err, os.Setenv(name, value))
	}
	return err
}

// claudeFiles are the variables whose value is a file Claude must be able to read.
var claudeFiles = []string{"NODE_EXTRA_CA_CERTS", "SSL_CERT_FILE", "CLAUDE_CODE_CLIENT_CERT", "CLAUDE_CODE_CLIENT_KEY"}

// inspectClaudeSettings checks that the current account can use the Claude
// settings at target. note says so when there are none.
func inspectClaudeSettings(target string, env func(string) string) (note string, err error) {
	account := accountName()
	file, err := loadClaudeSettings(target)
	if errors.Is(err, fs.ErrPermission) {
		return "", unreadableSettings(target)
	}
	if err != nil {
		return "", err
	}
	if !file.exists {
		note = fmt.Sprintf("%s has no Claude settings at %s. Claude sees only the service environment", account, target)
	}
	configured, _ := file.tree["env"].(map[string]any)
	var problems []error
	for _, name := range claudeFiles {
		path, ok := configured[name].(string)
		if !ok {
			path = env(name)
		}
		if path == "" {
			continue
		}
		if err := readable(path); err != nil {
			problems = append(problems, fmt.Errorf("%s: %s cannot use it: %w", name, account, err))
		}
	}
	helper, _ := file.tree[keyHelper].(string)
	if err := inspectHelper(helper, env("HOME")); err != nil {
		problems = append(problems, fmt.Errorf("%s: %s cannot use it: %w", keyHelper, account, err))
	}
	return note, errors.Join(problems...)
}

// inspectHelper checks the program in a key helper command, or the script after
// an interpreter. A shell runs the command, so only plain paths can be checked.
func inspectHelper(command, home string) error {
	for i, word := range strings.Fields(command) {
		if rest, ok := strings.CutPrefix(word, "~/"); ok && home != "" {
			word = filepath.Join(home, rest)
		}
		if i > 1 || !filepath.IsAbs(word) {
			continue
		}
		info, err := os.Stat(word)
		if err != nil {
			return err
		}
		if i == 0 && info.Mode()&0111 == 0 {
			return fmt.Errorf("%s is not executable", word)
		}
		if i == 1 {
			return readable(word)
		}
	}
	return nil
}

func readable(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return file.Close()
}
