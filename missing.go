package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// How programs name a path that is not there. Only plain characters count, so
// the path can be repeated in Markdown.
var missingPath = []*regexp.Regexp{
	regexp.MustCompile(`['‘]([\pL\pN_./+@ -]+)['’]: No such file or directory`),
	regexp.MustCompile(`(?m)(?:^|[\s:])([\pL\pN_./+@-]+): (?:No such file or directory|Directory nonexistent|nonexistent directory)`),
	regexp.MustCompile(`(?:No such file or directory: |ENOENT: no such file or directory, \w+ )'([\pL\pN_./+@ -]+)'`),
	regexp.MustCompile(`(?m)no such file or directory: ([\pL\pN_./+@-]+)$`), // zsh
}

var plainPath = regexp.MustCompile(`^[\pL\pN_./+@ -]+$`)

// missingClue looks up the paths an error names, and says which folder is not
// there or which link leads nowhere. A missing file alone gives no clue,
// because the error already says that.
func missingClue(output, cwd string) string {
	for _, re := range missingPath {
		for _, m := range re.FindAllStringSubmatch(output, 5) {
			if c := whatIsMissing(m[1], cwd); c != "" {
				return c
			}
		}
	}
	return ""
}

func whatIsMissing(name, cwd string) string {
	if cwd == "" {
		return ""
	}
	parts := strings.Split(name, "/")
	for i := range parts {
		short := strings.Join(parts[:i+1], "/")
		if short == "" || parts[i] == "" {
			continue
		}
		p := short
		if !filepath.IsAbs(p) {
			p = cwd + "/" + p // not Join, which would undo link/..
		}
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			if err != nil {
				return ""
			}
			continue
		}
		if to, err := os.Readlink(p); err == nil {
			if !plainPath.MatchString(to) {
				return fmt.Sprintf("`%s` is a link to something that does not exist here.", short)
			}
			s := fmt.Sprintf("`%s` is a link to `%s`, which does not exist here.", short, to)
			if filepath.IsAbs(to) {
				s += " A link with a full path breaks when it is copied to another machine or into a container."
			}
			return s
		}
		if i == len(parts)-1 {
			return ""
		}
		folder := strings.Join(parts[:len(parts)-1], "/")
		if filepath.IsAbs(name) {
			return fmt.Sprintf("the folder `%s` does not exist here. If the command should fill it, create it first: `mkdir -p '%s'`", short, folder)
		}
		s := fmt.Sprintf("there is no folder `%s` where the command started.", short)
		return s + fmt.Sprintf(" If the command should fill it, create it first: `mkdir -p '%s'`. Git does not save empty folders.", folder)
	}
	return ""
}
