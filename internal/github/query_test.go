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
		{"repo:a/b/../.. repo:foo/bar?x=1 repo:../etc is:open", nil},
	}
	for _, tc := range tests {
		got := ExtractRepos(tc.query)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("ExtractRepos(%q) = %v, want %v", tc.query, got, tc.want)
		}
	}
}

func TestValidRepo(t *testing.T) {
	valid := []string{"acme/app", "jrmurray000/gh-watch", "my_org/repo.name-1"}
	for _, r := range valid {
		if !ValidRepo(r) {
			t.Errorf("ValidRepo(%q) = false, want true", r)
		}
	}
	invalid := []string{"", "noslash", "a/b/c", "../foo", "foo/..", "a/b?q=1", "a/b#frag", "a/b c"}
	for _, r := range invalid {
		if ValidRepo(r) {
			t.Errorf("ValidRepo(%q) = true, want false", r)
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
