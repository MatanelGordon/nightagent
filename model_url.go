package main

import (
	"fmt"
	"net/url"
	"strings"
)

const modelURLCredentialMessage = "Enter the token in its own field, not in the URL."

// modelURLCredential returns the encoded and decoded secret carried in an HTTP
// URL. A password is the secret when present; otherwise the username is. Old
// configurations may still contain either form, so file validation permits it.
func modelURLCredential(raw string) (string, string, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User == nil {
		return "", "", false
	}
	written := parsed.User.String()
	if password, set := parsed.User.Password(); set {
		_, written, _ = strings.Cut(written, ":")
		return written, password, true
	}
	return written, parsed.User.Username(), true
}

// publicModelURL keeps an existing URL identifiable without exposing any user
// information. The fixed form can be sent back unchanged to retain the URL.
func publicModelURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User == nil {
		return raw
	}
	parsed.User = nil
	clean := parsed.String()
	prefix := parsed.Scheme + "://"
	if !strings.HasPrefix(clean, prefix) {
		return clean
	}
	return prefix + "…@" + strings.TrimPrefix(clean, prefix)
}

func retainedPublicModelURL(sent, saved string) bool {
	_, _, secret := modelURLCredential(saved)
	return secret && sent == publicModelURL(saved)
}

func modelURLCredentialFields(s *settings) []string {
	var result []string
	if _, _, ok := modelURLCredential(s.str("report", "url")); ok {
		result = append(result, "report.url")
	}
	for _, model := range s.modelList() {
		if model.ID == defaultModelID {
			continue
		}
		if _, _, ok := modelURLCredential(model.URL); ok {
			result = append(result, "models."+model.ID+".url")
		}
	}
	return result
}

func modelURLCredentialWarning(s *settings) string {
	fields := modelURLCredentialFields(s)
	if len(fields) == 0 {
		return ""
	}
	tokens := make([]string, len(fields))
	for i, field := range fields {
		tokens[i] = strings.TrimSuffix(field, ".url") + ".token"
	}
	return fmt.Sprintf("Move the credentials in %s to %s.", strings.Join(fields, ", "), strings.Join(tokens, ", "))
}
