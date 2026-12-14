package readonly

import (
	"regexp"
	"strings"
)

var readOnlyCommands = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true, "wc": true, "sort": true,
	"uniq": true, "cut": true, "tr": true, "echo": true, "pwd": true, "tree": true,
	"rg": true, "grep": true, "fd": true, "find": true, "diff": true, "stat": true,
	"file": true, "jq": true, "sed": true, "awk": true, "which": true, "where": true,
	"date": true, "whoami": true, "uname": true,
	"git": true, "npm": true, "pnpm": true, "yarn": true,
}

var readOnlyGit = map[string]bool{
	"status": true, "log": true, "diff": true, "show": true, "branch": true,
	"grep": true, "ls-files": true, "remote": true, "rev-parse": true,
	"describe": true, "blame": true, "tag": true, "shortlog": true,
}

var readOnlyNpm = map[string]bool{
	"list": true, "ls": true, "view": true, "info": true, "why": true, "outdated": true,
}

var gitGlobalWithValue = map[string]bool{
	"-C": true, "--git-dir": true, "--work-tree": true, "--namespace": true,
}

var gitGlobalBare = map[string]bool{
	"--no-pager": true, "--no-optional-locks": true, "--literal-pathspecs": true,
	"--no-replace-objects": true, "--bare": true, "--paginate": true, "-p": true,
}

var (
	branchMutationFlag = regexp.MustCompile(`^-[a-zA-Z]*[dDmMcC]$`)
	branchMutationLong = regexp.MustCompile(`^--(delete|move|copy|set-upstream|edit-description)`)
	sedInPlace         = regexp.MustCompile(`^-[a-zA-Z]*i`)
	devNullRedirect    = regexp.MustCompile(`\d?>\s*/dev/null`)
	anyRedirect        = regexp.MustCompile(`(^|[^<])>{1,2}`)
)

var shellOutWords = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "-delete": true,
	"-exec": true, "-execdir": true, "-ok": true,
}

func stripGitGlobals(args []string) []string {
	i := 0
	for i < len(args) {
		arg := args[i]
		if gitGlobalBare[arg] {
			i++
			continue
		}
		if eq := strings.Index(arg, "="); eq > 0 && gitGlobalWithValue[arg[:eq]] {
			i++
			continue
		}
		if gitGlobalWithValue[arg] {
			i += 2
			continue
		}
		return args[i:]
	}
	return nil
}

func isReadOnlyGit(args []string) bool {
	if len(args) == 0 {
		return false
	}
	sub := args[0]
	if !readOnlyGit[sub] {
		return false
	}
	rest := args[1:]
	switch sub {
	case "branch":
		for _, a := range rest {
			if branchMutationFlag.MatchString(a) || branchMutationLong.MatchString(a) {
				return false
			}
		}
		return true
	case "tag":
		return len(rest) == 0 || rest[0] == "-l" || rest[0] == "--list"
	case "remote":
		if len(rest) == 0 {
			return true
		}
		switch rest[0] {
		case "-v", "show", "get-url":
			return true
		}
		return false
	}
	return true
}

func IsReadOnlyBash(command string) bool {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return true
	}

	// Allow redirects to /dev/null, reject any other redirection.
	scrubbed := devNullRedirect.ReplaceAllString(trimmed, "")
	if anyRedirect.MatchString(scrubbed) || strings.Contains(scrubbed, "tee") {
		return false
	}
	if strings.Contains(scrubbed, "system(") {
		return false
	}
	// Command and process substitution execute arbitrary shell, so any
	// $(...), `...` or <(...) makes the line mutating, wherever it sits.
	if strings.Contains(scrubbed, "$(") || strings.Contains(scrubbed, "`") ||
		strings.Contains(scrubbed, "<(") {
		return false
	}

	for _, raw := range regexp.MustCompile(`&&|\|\||;|\n|\|`).Split(scrubbed, -1) {
		words := strings.Fields(raw)
		if len(words) == 0 {
			continue
		}
		head := words[0]
		if !readOnlyCommands[head] {
			return false
		}
		rest := words[1:]
		// Shell-outs, in-place edits, and file-emitting flags are mutations.
		for _, w := range rest {
			if shellOutWords[w] || strings.HasPrefix(w, "--output") {
				return false
			}
		}
		if head == "sed" {
			for _, w := range rest {
				if sedInPlace.MatchString(w) || w == "--in-place" {
					return false
				}
			}
		}
		if head == "git" && !isReadOnlyGit(stripGitGlobals(rest)) {
			return false
		}
		if (head == "npm" || head == "pnpm" || head == "yarn") && !readOnlyNpm[firstOrEmpty(rest)] {
			return false
		}
	}
	return true
}

func firstOrEmpty(words []string) string {
	if len(words) == 0 {
		return ""
	}
	return words[0]
}
