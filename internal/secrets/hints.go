package secrets

import (
	"fmt"
	"regexp"
	"strings"
)

// authFailure matches output that says credentials were missing or
// refused, as pnpm's "ERR_PNPM_FETCH_404 ... No authorization header was
// set" or an HTTP 401 does.
var authFailure = regexp.MustCompile(`(?i)\b(unauthori[sz]ed|authori[sz]ation|authenticat\w*|credentials?|forbidden|access denied|permission denied|invalid (api )?(key|token)|bad token|(missing|no) (api )?(key|token)|license|E40[13]\b|ERR_PNPM_FETCH_40[134]|\b40[13]\b)`)

// credentialKey matches key names that hold credentials.
var credentialKey = regexp.MustCompile(`(?i)(SECRET|TOKEN|KEY|PASSWORD|PASSWD|LICENSE|CREDENTIAL|AUTH)`)

// Related picks the placeholders that may explain output, a failed
// process's or setup's last lines: those whose key it names, or, when it
// reads like a refused login, every credential-looking one.
func Related(placeholders []Placeholder, output string) []Placeholder {
	var named, creds []Placeholder
	auth := authFailure.MatchString(output)
	for _, p := range placeholders {
		switch {
		case regexp.MustCompile(`\b` + regexp.QuoteMeta(p.Key) + `\b`).MatchString(output):
			named = append(named, p)
		case auth && credentialKey.MatchString(p.Key):
			creds = append(creds, p)
		}
	}
	if len(named) > 0 {
		return named
	}
	return creds
}

// Hints are the lines that point a failed process of repo at its related
// placeholders, one per file.
func Hints(repo string, related []Placeholder) []string {
	var files []string
	byFile := map[string][]string{}
	for _, p := range related {
		if _, ok := byFile[p.File]; !ok {
			files = append(files, p.File)
		}
		byFile[p.File] = append(byFile[p.File], p.Key)
	}
	var out []string
	for _, f := range files {
		keys := byFile[f]
		is, it := "is a placeholder", "it"
		if len(keys) > 1 {
			is, it = "are placeholders", "them"
		}
		out = append(out, fmt.Sprintf("%s in %s %s, which may be why this failed; set %s with `neptuno secrets %s` or edit the file", strings.Join(keys, ", "), f, is, it, repo))
	}
	return out
}
