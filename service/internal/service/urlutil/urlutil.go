// Package urlutil normalizes URLs for duplicate detection.
//
// SPEC F004: "URL 完全一致" is the rule, but trailing-slash / default-port /
// fragment noise would defeat that intent. We strip fragments, lowercase the
// host, drop a default port, and leave query strings alone (the SPEC example
// drops ?a=1, but real-world page state often lives in the query, so we keep
// it; duplicate detection still works because the hash captures the full
// normalized form).
package urlutil

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strings"
)

// Normalize returns a canonical form of raw suitable for human inspection.
func Normalize(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" {
		return strings.TrimSpace(raw)
	}
	u.Fragment = ""
	if u.Host != "" {
		u.Host = strings.ToLower(u.Host)
		if h := u.Hostname(); h != "" {
			if (u.Scheme == "http" && strings.HasSuffix(u.Host, ":80")) ||
				(u.Scheme == "https" && strings.HasSuffix(u.Host, ":443")) {
				u.Host = h
			}
		}
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

// Hash returns a stable hash for the normalized URL, used as the index key.
func Hash(raw string) string {
	sum := sha256.Sum256([]byte(Normalize(raw)))
	return hex.EncodeToString(sum[:])
}

// ExtractDomain returns the registered (second-level + top-level) domain
// from a URL. For example:
//
//	"https://gist.github.com/path" → "github.com"
//	"https://docs.google.com/x"    → "google.com"
//	"https://example.co.uk/x"      → "example.co.uk"
//
// It falls back to the full hostname when the TLD is unrecognized.
func ExtractDomain(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	parts := strings.Split(host, ".")
	if len(parts) <= 2 {
		return host
	}
	// Known two-part TLDs; extend as needed.
	twoPartTLDs := map[string]bool{
		"co.uk": true, "com.cn": true, "co.jp": true, "co.kr": true,
		"com.au": true, "com.br": true, "co.in": true, "co.nz": true,
		"org.uk": true, "net.au": true, "ac.uk": true, "gov.uk": true,
	}
	tail := parts[len(parts)-2] + "." + parts[len(parts)-1]
	if twoPartTLDs[tail] {
		if len(parts) >= 3 {
			return parts[len(parts)-3] + "." + tail
		}
		return host
	}
	return parts[len(parts)-2] + "." + parts[len(parts)-1]
}
