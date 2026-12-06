package export

import "regexp"

type secretRule struct {
	kind string
	re   *regexp.Regexp
}

var secretRules = []secretRule{
	{kind: "Anthropic API key", re: regexp.MustCompile(`sk-ant-[a-z0-9]+-[A-Za-z0-9_-]{20,}`)},
	{kind: "Google API key", re: regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`)},
	{kind: "GitHub token", re: regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{40,}`)},
	{kind: "AWS access key", re: regexp.MustCompile(`(?:AKIA|ASIA)[0-9A-Z]{16}`)},
	{kind: "Slack token", re: regexp.MustCompile(`xox[abprs]-[A-Za-z0-9-]{20,}`)},
	{kind: "Private key", re: regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY`)},
}

// DetectSecrets scans exported text for high-confidence credential prefixes and
// returns the distinct human-readable credential kinds found (never the secret
// values themselves), so callers can warn before sharing an export.
func DetectSecrets(text string) []string {
	if text == "" {
		return nil
	}
	var found []string
	for _, r := range secretRules {
		if r.re.MatchString(text) {
			found = append(found, r.kind)
		}
	}
	return found
}
