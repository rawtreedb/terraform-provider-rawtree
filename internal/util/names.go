package util

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

var nonAlphanumericHyphen = regexp.MustCompile(`[^a-z0-9-]`)

// SanitizeResourceName produces an AWS-safe name: lowercase, alphanumeric + hyphens,
// with a short hash suffix for uniqueness, max 40 chars total.
// A salt changes only the hash: use it when the same raw name can exist twice in one AWS account.
func SanitizeResourceName(raw string, salt ...string) string {
	name := strings.ToLower(raw)
	name = strings.ReplaceAll(name, "_", "-")
	name = nonAlphanumericHyphen.ReplaceAllString(name, "")
	for strings.Contains(name, "--") {
		name = strings.ReplaceAll(name, "--", "-")
	}
	name = strings.Trim(name, "-")

	h := sha256.Sum256([]byte(strings.Join(append([]string{raw}, salt...), "\x00")))
	hash := hex.EncodeToString(h[:4]) // 8 hex chars

	maxPrefix := 40 - len(hash) - 1 // 1 for the hyphen separator
	if len(name) > maxPrefix {
		name = name[:maxPrefix]
	}
	name = strings.TrimRight(name, "-")

	return fmt.Sprintf("%s-%s", name, hash)
}

// HashString returns the full SHA-256 hex hash of the input.
func HashString(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// ExtractBaseURL strips the /v1/{org}/{project}/tables/{table}?transform=firehose
// path from a full Firehose endpoint URL, returning just the scheme+host portion.
// For example: "https://api.example.com/v1/org/proj/tables/t?transform=firehose"
// returns "https://api.example.com".
func ExtractBaseURL(endpointURL string) string {
	idx := strings.Index(endpointURL, "/v1/")
	if idx > 0 {
		return endpointURL[:idx]
	}
	return endpointURL
}

// DatabaseOrProject returns database, else the deprecated project alias. A
// project of provider v0.1.0 became the database with the same name.
func DatabaseOrProject(database, project types.String) types.String {
	if !project.IsNull() && (database.IsNull() || database.IsUnknown()) {
		return project
	}
	return database
}
