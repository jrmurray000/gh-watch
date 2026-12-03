package github

import (
	"reflect"
	"testing"
)

func TestExtractRepos(t *testing.T) {
	tests := []struct {
		query string
		want  []string
	}{
		{"repo:acme/app is:open", []string{"acme/app"}},
		{"is:open repo:acme/app repo:acme/web repo:ACME/app", []string{"acme/app", "acme/web"}},
		{"is:open author:@me", nil},
		{"repo:invalid is:open", nil},
	}
	for _, tc := range tests {
		got := ExtractRepos(tc.query)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ExtractRepos(%q) = %v, want %v", tc.query, got, tc.want)
		}
	}
}

func TestScopeQueryForType(t *testing.T) {
	got := ScopeQueryForType("repo:acme/app is:open is:issue author:@me", "pr")
	want := "repo:acme/app is:open author:@me is:pr"
	if got != want {
		t.Errorf("ScopeQueryForType = %q, want %q", got, want)
	}
}

func TestWithRepo(t *testing.T) {
	if got := WithRepo("is:open author:@me", "acme/app", false); got != "repo:acme/app is:open author:@me" {
		t.Errorf("WithRepo add = %q", got)
	}
	if got := WithRepo("repo:old/repo is:open", "acme/app", true); got != "repo:acme/app is:open" {
		t.Errorf("WithRepo replace = %q", got)
	}
}

func TestRepoFromAPIURL(t *testing.T) {
	got := RepoFromAPIURL("https://api.github.com/repos/octocat/hello-world")
	if got != "octocat/hello-world" {
		t.Errorf("RepoFromAPIURL = %q, want octocat/hello-world", got)
	}
}
