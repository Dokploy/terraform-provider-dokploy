package hooks

import (
	"regexp"
	"strings"
)

// AppNameSuffixLen is what buildAppName in Dokploy appends: "-" plus 6
// lowercase alphanumerics.
const AppNameSuffixLen = 7

var appNameSuffix = regexp.MustCompile(`^(.+)-[a-z0-9]{6}$`)

// StripAppNameSuffix derives app_name_prefix from a server-side appName.
func StripAppNameSuffix(appName string) string {
	if m := appNameSuffix.FindStringSubmatch(appName); m != nil {
		return m[1]
	}
	return appName
}

// AppNameHasPrefix reports whether appName is prefix itself or prefix plus
// a buildAppName suffix.
func AppNameHasPrefix(appName, prefix string) bool {
	if appName == prefix {
		return true
	}
	rest, ok := strings.CutPrefix(appName, prefix)
	return ok && len(rest) == AppNameSuffixLen && appNameSuffix.MatchString("x"+rest)
}
