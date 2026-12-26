package main

import (
	"fmt"
	"regexp"
)

var (
	sudoPrompt   = regexp.MustCompile(`^\[sudo[^\]]*\]`)
	sudoPassword = regexp.MustCompile(`sudo: (?:a terminal is required to read the password|a password is required|no tty present and no askpass|sorry, you must have a tty|interactive authentication is required)|su: must be run from a terminal`)
	sudoRefused  = regexp.MustCompile(`is not in the sudoers file|is not allowed to (?:execute|run) .+ as `)
	sudoPath     = regexp.MustCompile(`sudo: ([\w.+-]+): command not found`)
	needsRoot    = regexp.MustCompile(`(?i)\bmust be (?:run |executed )?(?:as |by |with )?(?:the )?(?:root|superuser)\b|\bare you root\?|\b(?:requires?|needs?) (?:to be run as )?root\b|\b(?:please|only) run (?:this )?(?:script )?as root\b`)
)

const sudoFix = "Run the whole job as root, such as from root's crontab, or let this account run only that command without a password (sudo visudo)."

// sudoClue explains sudo and root errors. They often come from a script that
// another script runs, so the command itself may not mention sudo.
func sudoClue(output string) string {
	if m := sudoPath.FindStringSubmatch(output); m != nil {
		return fmt.Sprintf("sudo uses its own PATH, so it can miss `%s` even when your shell finds it. Give sudo the full path.", m[1])
	}
	switch {
	case sudoRefused.MatchString(output):
		return "this account may not use sudo for that. Someone with root has to allow it (sudo visudo)."
	case sudoPassword.MatchString(output):
		return "something in the command uses sudo or su, which wants a password, and nobody can type one. " + sudoFix
	case needsRoot.MatchString(output):
		return "something in the command wants to run as root. It can be a script that this one runs."
	}
	return ""
}
