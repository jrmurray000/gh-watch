package github

import (
	"regexp"
	"strings"
)

var validRepoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// ValidRepo reports whether repo is a safe "owner/name" identifier suitable for API URL paths.
func ValidRepo(repo string) bool {
	if !validRepoPattern.MatchString(repo) {
		return false
	}
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return false
	}
	if owner == "." || owner == ".." || name == "." || name == ".." {
		return false
	}
	return true
}

// ExtractRepos parses all valid repo:owner/name qualifiers from a GitHub faceted search query.
func ExtractRepos(query string) []string {
	var repos []string
	seen := make(map[string]struct{})
	for _, tok := range strings.Fields(query) {
		lower := strings.ToLower(tok)
		if !strings.HasPrefix(lower, "repo:") {
			continue
		}
		repo := strings.TrimSpace(tok[len("repo:"):])
		repo = strings.Trim(repo, `"'`)
		if !ValidRepo(repo) {
			continue
		}
		key := strings.ToLower(repo)
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			repos = append(repos, repo)
		}
	}
	return repos
}

// ScopeQueryForType takes a user's faceted search query and scopes it to either
// "pr" or "issue", stripping any conflicting is:pr / is:issue / type:pr / type:issue tokens.
func ScopeQueryForType(query, kind string) string {
	var parts []string
	for _, tok := range strings.Fields(query) {
		lower := strings.ToLower(tok)
		if lower == "is:pr" || lower == "is:issue" || lower == "type:pr" || lower == "type:issue" {
			continue
		}
		parts = append(parts, tok)
	}
	parts = append(parts, "is:"+kind)
	return strings.Join(parts, " ")
}

// WithRepo returns a query with repo:<owner/name> added if no repo: qualifier is present,
// or replaces existing repo: qualifiers when replace is true.
func WithRepo(query, repo string, replace bool) string {
	repo = strings.TrimSpace(repo)
	if !ValidRepo(repo) {
		return strings.TrimSpace(query)
	}
	var parts []string
	hasRepo := false
	for _, tok := range strings.Fields(query) {
		if strings.HasPrefix(strings.ToLower(tok), "repo:") {
			if replace {
				continue
			}
			hasRepo = true
		}
		parts = append(parts, tok)
	}
	if !hasRepo || replace {
		parts = append([]string{"repo:" + repo}, parts...)
	}
	return strings.Join(parts, " ")
}

// RepoFromAPIURL extracts "owner/name" from a GitHub repository_url like
// "https://api.github.com/repos/owner/name".
func RepoFromAPIURL(apiURL string) string {
	const marker = "/repos/"
	idx := strings.Index(apiURL, marker)
	if idx < 0 {
		return ""
	}
	rest := apiURL[idx+len(marker):]
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return ""
	}
	repo := parts[0] + "/" + parts[1]
	if !ValidRepo(repo) {
		return ""
	}
	return repo
}
