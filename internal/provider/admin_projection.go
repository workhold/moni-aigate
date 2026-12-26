package provider

import (
	"regexp"
	"strings"
	"unicode"
)

var credentialPattern = regexp.MustCompile(`(?i)(nap_|sk-|mg_|bearer\s)[a-z0-9_-]{8,}`)

// SafeAdminText checks display fields before they become observation or
// connection metadata. Management keys need not have a recognizable prefix.
func SafeAdminText(value string, limit int, keys ...string) bool {
	if strings.TrimSpace(value) == "" || len(value) > limit || strings.ContainsFunc(value, unicode.IsControl) || credentialPattern.MatchString(value) {
		return false
	}
	for _, key := range keys {
		if key != "" && strings.Contains(value, key) {
			return false
		}
	}
	return true
}
