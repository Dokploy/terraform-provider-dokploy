// Package hooks holds the hand-written behavior shared by many resources:
// dotenv env maps, app name derivation, deploy and wait, force destroy.
package hooks

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// jsSpace is JavaScript's \s, which is wider than RE2's.
const jsSpace = `[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`

// dotenvLine ports LINE from dotenv 16.4.5 (lib/main.js), which is what
// Dokploy uses to parse env blobs. godotenv differs on quoting and comments.
var dotenvLine = regexp.MustCompile(`(?m)(?:^|^)` + jsSpace + `*(?:export` + jsSpace + `+)?([\w.-]+)(?:` + jsSpace + `*=` + jsSpace + `*?|:` + jsSpace + `+?)(` + jsSpace + `*'(?:\\'|[^'])*'|` + jsSpace + `*"(?:\\"|[^"])*"|` + jsSpace + "*`(?:\\\\`|[^`])*`" + `|[^#\r\n]+)?` + jsSpace + `*(?:#.*)?(?:$|$)`)

var (
	envKeyPattern = regexp.MustCompile(`^[\w.-]+$`)
	crlf          = regexp.MustCompile(`\r\n?`)
)

const EncryptedPrefix = "enc:v1:"

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x00a0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// ParseDotenv behaves like dotenv.parse from dotenv 16.4.5. Later keys win.
func ParseDotenv(src string) map[string]string {
	out := map[string]string{}
	lines := crlf.ReplaceAllString(src, "\n")
	for _, m := range dotenvLine.FindAllStringSubmatch(lines, -1) {
		key := m[1]
		value := strings.TrimFunc(m[2], isJSSpace)
		if value == "" {
			out[key] = ""
			continue
		}
		quote := value[0]
		// JS: value.replace(/^(['"`])([\s\S]*)\1$/mg, '$2'). Quoted
		// alternatives always end with their quote after trimming, so this
		// strips one matching pair.
		if (quote == '\'' || quote == '"' || quote == '`') && len(value) >= 2 && value[len(value)-1] == quote {
			value = value[1 : len(value)-1]
		}
		if quote == '"' {
			value = strings.ReplaceAll(value, `\n`, "\n")
			value = strings.ReplaceAll(value, `\r`, "\r")
		}
		out[key] = value
	}
	return out
}

// SerializeDotenv renders env with sorted keys so ParseDotenv(result) == env.
func SerializeDotenv(env map[string]string) (string, error) {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		line, err := dotenvLineFor(k, env[k])
		if err != nil {
			return "", err
		}
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	return b.String(), nil
}

func dotenvLineFor(key, value string) (string, error) {
	if err := ValidateEnvKey(key); err != nil {
		return "", err
	}
	v, err := quoteDotenvValue(value)
	if err != nil {
		return "", fmt.Errorf("env %q: %w", key, err)
	}
	return key + "=" + v, nil
}

func ValidateEnvKey(key string) error {
	if !envKeyPattern.MatchString(key) {
		return fmt.Errorf("env key %q is invalid: only letters, digits, '_', '.' and '-' are allowed", key)
	}
	return nil
}

// ValidateEnvValue reports whether value survives a dotenv round trip.
func ValidateEnvValue(value string) error {
	_, err := quoteDotenvValue(value)
	return err
}

func needsQuoting(v string) bool {
	if v == "" {
		return false
	}
	if strings.ContainsAny(v, "#\n\r") {
		return true
	}
	if strings.TrimFunc(v, isJSSpace) != v {
		return true
	}
	switch v[0] {
	case '"', '\'', '`':
		return true
	}
	return false
}

func quoteDotenvValue(v string) (string, error) {
	if !needsQuoting(v) {
		return v, nil
	}
	hasCR := strings.Contains(v, "\r")
	// Double quotes turn the two-character sequences \n and \r into control
	// characters, so they are only safe when the value has neither.
	if !strings.Contains(v, `"`) && !strings.Contains(v, `\n`) && !strings.Contains(v, `\r`) {
		return `"` + strings.ReplaceAll(v, "\r", `\r`) + `"`, nil
	}
	// A bare CR is normalized away by the parser; only the double-quote
	// escape can carry it.
	if !hasCR {
		if !strings.Contains(v, "'") {
			return "'" + v + "'", nil
		}
		if !strings.Contains(v, "`") {
			return "`" + v + "`", nil
		}
	}
	return "", fmt.Errorf("value cannot be represented in a dotenv file: it contains single quotes, double quotes and backticks (or a carriage return together with a quote or a literal \\n), which Dokploy's dotenv parser cannot read back")
}

// IsUndecryptable reports whether Dokploy returned ciphertext instead of the
// env blob, which happens when the server's encryption secret changed.
func IsUndecryptable(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), EncryptedPrefix) {
			return true
		}
	}
	return false
}

// UnescapedInterpolation reports values that look like shell-style ${VAR}
// references, which Dokploy does not expand. Dokploy references use double
// braces (${{project.X}}), written $${{project.X}} in HCL.
func UnescapedInterpolation(value string) bool {
	for i := 0; i+1 < len(value); i++ {
		if value[i] == '$' && value[i+1] == '{' && (i+2 >= len(value) || value[i+2] != '{') {
			return true
		}
	}
	return false
}
