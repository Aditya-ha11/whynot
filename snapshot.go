package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"
)

// Context is everything whynot can recreate when it runs a command again.
type Context struct {
	Argv   []string          `json:"argv,omitempty"`
	Script string            `json:"script,omitempty"` // set by -c, run with $SHELL
	Cwd    string            `json:"cwd"`
	Env    map[string]string `json:"env"`
	Umask  int               `json:"umask"`
	NoFile uint64            `json:"nofile,omitempty"` // 0 means unlimited or unknown
	TTY    [3]bool           `json:"tty"`
}

// Snapshot is one recorded run.
type Snapshot struct {
	Version    int       `json:"version"`
	ID         string    `json:"id"`
	Time       time.Time `json:"time"`
	Context    Context   `json:"context"`
	Redacted   []string  `json:"redacted,omitempty"`
	Place      string    `json:"place"`
	Host       string    `json:"host"`
	OS         string    `json:"os"`
	Arch       string    `json:"arch"`
	UID        int       `json:"uid"`
	Groups     []int     `json:"groups,omitempty"`
	Program    string    `json:"program,omitempty"`
	ExitCode   int       `json:"exit_code"`
	DurationMS int64     `json:"duration_ms"`
	Stderr     string    `json:"stderr,omitempty"`
}

func (c Context) clone() Context {
	n := c
	n.Argv = append([]string(nil), c.Argv...)
	n.Env = make(map[string]string, len(c.Env))
	for k, v := range c.Env {
		n.Env[k] = v
	}
	return n
}

func (c Context) command() string {
	if c.Script != "" {
		return c.Script
	}
	q := make([]string, len(c.Argv))
	for i, a := range c.Argv {
		q[i] = shellQuote(a)
	}
	return strings.Join(q, " ")
}

// Variables the shell updates by itself, so they are never a useful answer.
var noisyVars = map[string]bool{"_": true, "SHLVL": true, "PWD": true, "OLDPWD": true}

func currentEnv() map[string]string {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" || noisyVars[k] || strings.HasPrefix(k, "WHYNOT_") {
			continue
		}
		env[k] = v
	}
	return env
}

// probeLimits asks a child shell, because the Go runtime raises its own
// open-file limit at startup and only children see the original.
func probeLimits() (umask int, nofile uint64) {
	umask = 0o022
	cmd := exec.Command("/bin/sh", "-c", "umask; ulimit -Sn")
	cmd.Dir = "/"
	out, err := cmd.Output()
	if err != nil {
		return
	}
	f := strings.Fields(string(out))
	if len(f) > 0 {
		if n, err := strconv.ParseInt(f[0], 8, 32); err == nil {
			umask = int(n)
		}
	}
	if len(f) > 1 {
		nofile, _ = strconv.ParseUint(f[1], 10, 64)
	}
	return
}

func capture(argv []string, script string) (Snapshot, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return Snapshot{}, fmt.Errorf("cannot read the current folder: %w", err)
	}
	env := currentEnv()
	umask, nofile := probeLimits()
	host, _ := os.Hostname()
	groups, _ := os.Getgroups()
	sort.Ints(groups)
	id := make([]byte, 3)
	_, _ = rand.Read(id)
	now := time.Now()
	s := Snapshot{
		Version: 1,
		ID:      now.Format("20060102-150405-") + hex.EncodeToString(id),
		Time:    now,
		Context: Context{
			Argv: argv, Script: script, Cwd: cwd, Env: env, Umask: umask, NoFile: nofile,
			TTY: [3]bool{term.IsTerminal(0), term.IsTerminal(1), term.IsTerminal(2)},
		},
		Place: detectPlace(env), Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH,
		UID: os.Getuid(), Groups: groups,
	}
	s.Program, _ = resolve(s.Context)
	return s, nil
}

func detectPlace(env map[string]string) string {
	switch {
	case env["GITHUB_ACTIONS"] == "true":
		return "github"
	case env["CI"] != "" && env["CI"] != "false":
		return "ci"
	case parentIsCron():
		return "cron"
	case env["INVOCATION_ID"] != "" && !term.IsTerminal(0):
		return "systemd"
	case term.IsTerminal(0):
		return "terminal"
	}
	return "other"
}

// parentIsCron walks up the process tree, since cron starts a shell first.
func parentIsCron() bool {
	pid := os.Getppid()
	for i := 0; i < 5 && pid > 1; i++ {
		parent, name, ok := process(pid)
		if !ok {
			return false
		}
		if name = strings.ToLower(filepath.Base(name)); name == "cron" || name == "crond" {
			return true
		}
		pid = parent
	}
	return false
}

func process(pid int) (parent int, name string, ok bool) {
	// Small Linux systems have no ps, or one without -p, so read /proc there.
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		s := string(b)
		open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if open < 0 || end < open {
			return 0, "", false
		}
		f := strings.Fields(s[end+1:])
		if len(f) < 2 {
			return 0, "", false
		}
		parent, err = strconv.Atoi(f[1])
		return parent, s[open+1 : end], err == nil
	}
	cmd := exec.Command("ps", "-o", "ppid=,comm=", "-p", strconv.Itoa(pid))
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	f := strings.Fields(string(out))
	if err != nil || len(f) < 2 {
		return 0, "", false
	}
	parent, err = strconv.Atoi(f[0])
	return parent, f[1], err == nil
}

// ---- secrets ----

var secretName = regexp.MustCompile(`(?i)(secret|token|passw|passphrase|credential|cookie|api_?key|access_?key|private|(^|_)(key|auth|pat|dsn|pass)$)`)
var secretValue = regexp.MustCompile(`(://[^/\s@]*:[^/\s@]+@|\bgh[pousr]_\w{16,}|github_pat_\w+|\bsk-[\w-]{16,}|\bAKIA[0-9A-Z]{12,}|\bxox[abprs]-|\beyJ[\w-]+\.[\w-]+\.|-----BEGIN |\bAIza[\w-]{20,}|\bglpat-[\w-]+)`)

func isSecret(name, value string) bool {
	return secretName.MatchString(name) || secretValue.MatchString(value)
}

// redact removes secret-looking values, and any copy of them in the saved error text.
func (s *Snapshot) redact() {
	s.Redacted = nil
	s.Context = s.Context.clone()
	for k, v := range s.Context.Env {
		if isSecret(k, v) {
			s.Redacted = append(s.Redacted, k)
			delete(s.Context.Env, k)
			if len(v) >= 4 {
				s.Stderr = strings.ReplaceAll(s.Stderr, v, "[hidden]")
			}
		}
	}
	sort.Strings(s.Redacted)
}

// ---- storage ----

func storeDir() (string, error) {
	if d := os.Getenv("WHYNOT_DIR"); d != "" {
		return d, nil
	}
	// Prefer the account's real home: $HOME is often one of the things that differs.
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		return filepath.Join(u.HomeDir, ".whynot"), nil
	}
	h, err := os.UserHomeDir()
	return filepath.Join(h, ".whynot"), err
}

func (s Snapshot) save(path string) (string, error) {
	if path == "" {
		d, err := storeDir()
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", err
		}
		path = filepath.Join(d, s.ID+".json")
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, append(b, '\n'), 0o600)
}

func loadFile(path string) (Snapshot, error) {
	var s Snapshot
	b, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("%s is not a whynot recording: %w", path, err)
	}
	if s.Version != 1 || (len(s.Context.Argv) == 0 && s.Context.Script == "") {
		return s, fmt.Errorf("%s is not a recording this version of whynot can read", path)
	}
	if s.Context.Env == nil {
		s.Context.Env = map[string]string{}
	}
	return s, nil
}

// load accepts a file path or the id of a stored recording.
func load(ref string) (Snapshot, error) {
	s, err := loadFile(ref)
	if err == nil || !errors.Is(err, os.ErrNotExist) {
		return s, err
	}
	d, derr := storeDir()
	if derr != nil {
		return s, derr
	}
	if s, err = loadFile(filepath.Join(d, filepath.Base(ref)+".json")); err != nil {
		return s, fmt.Errorf("no recording called %q", ref)
	}
	return s, nil
}

// loadAll returns stored recordings, newest first.
func loadAll() ([]Snapshot, error) {
	d, err := storeDir()
	if err != nil {
		return nil, err
	}
	files, _ := filepath.Glob(filepath.Join(d, "*.json"))
	var all []Snapshot
	for _, f := range files {
		if s, err := loadFile(f); err == nil {
			all = append(all, s)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Time.After(all[j].Time) })
	return all, nil
}
