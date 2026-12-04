package client

import (
	"encoding/json"
	"strings"
)

// SensitiveLogKeys are masked by tflog wherever they appear as log fields.
var SensitiveLogKeys = []string{
	"x-api-key", "api_key", "apiKey", "password", "databasePassword", "databaseRootPassword",
	"privateKey", "private_key", "secretAccessKey", "secret_access_key", "accessKey", "access_key",
	"encryptionKey", "encryption_key", "token", "refreshToken", "refresh_token", "env", "buildArgs", "buildSecrets",
	"previewEnv", "previewBuildArgs", "content",
}

const redacted = "***"

var sensitiveExact = map[string]bool{
	"env":              true,
	"buildargs":        true,
	"buildsecrets":     true,
	"privatekey":       true,
	"accesskey":        true,
	"access_key":       true,
	"encryptionkey":    true,
	"encryption_key":   true,
	"private_key":      true,
	"previewenv":       true,
	"previewbuildargs": true,
	"content":          true,
	"apikey":           true,
	"x-api-key":        true,
	"script":           true,
	"composefile":      true,
	"clientsecret":     true,
	"licensekey":       true,
}

func isSensitiveKey(k string) bool {
	lk := strings.ToLower(k)
	if sensitiveExact[lk] {
		return true
	}
	for _, frag := range []string{"password", "secret", "token"} {
		if strings.Contains(lk, frag) {
			return true
		}
	}
	return false
}

// RedactJSON returns body with the values of sensitive keys replaced, for
// TRACE logging. Non-JSON bodies are not logged at all.
func RedactJSON(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return "<non-JSON body omitted>"
	}
	out, err := json.Marshal(redactValue(v))
	if err != nil {
		return "<unencodable body omitted>"
	}
	return string(out)
}

func redactValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if isSensitiveKey(k) && val != nil {
				t[k] = redacted
				continue
			}
			t[k] = redactValue(val)
		}
		return t
	case []any:
		for i := range t {
			t[i] = redactValue(t[i])
		}
		return t
	default:
		return v
	}
}
