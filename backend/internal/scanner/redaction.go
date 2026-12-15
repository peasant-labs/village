package scanner

import (
	"regexp"
	"strings"
)

var patterns = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{"AWS Access Key", regexp.MustCompile(`AKIA[0-9A-Z]{16}`)},
	// AWS Secret Key matches a credential assignment only when the value has the
	// shape of an AWS secret access key (40 base64 characters, or 39/38 with
	// trailing "=" / "==" padding) after the key name in assignment, JSON or YAML
	// form. It intentionally does not match the key name alone, so redacted
	// placeholders such as <AWS_SECRET_KEY> and arbitrary short values pass.
	// The value shape and trailing boundary mirror the client rule
	// "aws_secret_key" in github.com/peasant-labs/redact v0.2.1 (RuleSetVersion
	// 3.2.1; the aws_secret_key pattern and filter are unchanged from 3.1.1).
	// The trigger sets differ: the client matches any 40-char base64 value
	// within 200 characters of an AWS keyword or access key ID (no key-name
	// requirement), while this server rule matches only when the value
	// immediately follows aws_secret_access_key with ":" or "=" (optionally
	// quoted). The separator allows only spaces and tabs, so a newline between
	// the key name and the value does not trigger the rule.
	{"AWS Secret Key", regexp.MustCompile(`(?i)aws_secret_access_key["']?[ \t]*[:=][ \t]*["']?(?:[A-Za-z0-9+/]{40}|[A-Za-z0-9+/]{39}=|[A-Za-z0-9+/]{38}==)(?:[^A-Za-z0-9+/=]|$)`)},
	{"GitHub Token", regexp.MustCompile(`gh[pousr]_[A-Za-z0-9_]{36,}`)},
	{"SSH Private Key", regexp.MustCompile(`-----BEGIN (RSA|DSA|EC|OPENSSH) PRIVATE KEY-----`)},
	{"Generic API Key", regexp.MustCompile(`(?i)(api[_-]?key|apikey)\s*[:=]\s*["']?[A-Za-z0-9_\-]{20,}`)},
	{"Home Directory Path", regexp.MustCompile(`/Users/[a-zA-Z0-9._-]+/`)},
	{"Windows User Path", regexp.MustCompile(`C:\\Users\\[a-zA-Z0-9._-]+\\`)},
	{"Slack Token", regexp.MustCompile(`xox[baprs]-[0-9A-Za-z\-]+`)},
	{"Private Key Value", regexp.MustCompile(`(?i)private[_-]?key\s*[:=]\s*["']?\S{20,}`)},
}

// ScanForSecrets checks the content for common secret patterns.
// Returns a list of detected issues. Empty list means content is clean.
func ScanForSecrets(content []byte) []string {
	text := string(content)
	var issues []string

	for _, p := range patterns {
		if p.pattern.MatchString(text) {
			// Findings are rule identifiers, never matched transcript data.
			issues = append(issues, p.name)
		}
	}

	return issues
}

// FormatScanErrors produces a user-friendly rejection message.
func FormatScanErrors(issues []string) string {
	// This is the outward diagnostic boundary. Even an unexpected collaborator
	// result cannot inject a credential, native key, path or payload preview.
	var safe []string
	for _, rule := range patterns {
		for _, issue := range issues {
			if issue == rule.name {
				safe = append(safe, rule.name)
				break
			}
		}
	}
	if len(safe) == 0 {
		safe = append(safe, "Sensitive content")
	}
	return "Redaction check failed. Potential secrets detected:\n- " + strings.Join(safe, "\n- ") +
		"\n\nPlease ensure the transcript is properly redacted before publishing."
}
