package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lookupMap(m map[string]string) Lookup {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestLoadEnvMandatory(t *testing.T) {
	_, errs := LoadEnv(lookupMap(map[string]string{}), ModeServe)
	if len(errs) < 2 {
		t.Fatalf("want errors for domain and repo URL, got %v", errs)
	}
}

func TestLoadEnvSecretFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "s")
	os.WriteFile(f, []byte("abc\n"), 0o444)
	e, errs := LoadEnv(lookupMap(map[string]string{
		"SEMIOTICS_DOMAIN":              "notes.example.com",
		"SEMIOTICS_REPO_URL":            "git@github.com:a/b.git",
		"SEMIOTICS_WEBHOOK_SECRET_FILE": f,
	}), ModeServe)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if e.WebhookSecret != "abc" {
		t.Fatalf("secret = %q", e.WebhookSecret)
	}
	_, errs = LoadEnv(lookupMap(map[string]string{
		"SEMIOTICS_DOMAIN": "notes.example.com", "SEMIOTICS_REPO_URL": "https://x/y.git",
		"SEMIOTICS_WEBHOOK_SECRET": "a", "SEMIOTICS_WEBHOOK_SECRET_FILE": f,
	}), ModeServe)
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "CFG-1") {
		t.Fatalf("want CFG-1 error, got %v", errs)
	}
}

func TestLoadEnvInvalid(t *testing.T) {
	_, errs := LoadEnv(lookupMap(map[string]string{
		"SEMIOTICS_DOMAIN":        "https://notes.example.com/x",
		"SEMIOTICS_REPO_URL":      "https://user:token@github.com/a/b.git",
		"SEMIOTICS_POLL_INTERVAL": "10s",
	}), ModeServe)
	if len(errs) != 3 {
		t.Fatalf("want 3 errors, got %d: %v", len(errs), errs)
	}
}

func TestLoadSite(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, SiteFile), []byte("site:\n  title: Notes\n  colour: red\npublish:\n  mode: opt-in\nfeatures:\n  search: false\n"), 0o644)
	s, errs, warns := LoadSite(dir, &Env{HomeNote: "Home.md"})
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if len(warns) != 1 || warns[0].Key != "site.colour" || warns[0].Line != 3 {
		t.Fatalf("warnings = %v", warns)
	}
	if s.Title != "Notes" || s.PublishMode != "opt-in" || s.Features["search"] || !s.Features["toc"] || s.Home != "Home.md" {
		t.Fatalf("site = %+v", s)
	}
	os.WriteFile(filepath.Join(dir, SiteFile), []byte("feed:\n  limit: many\n"), 0o644)
	_, errs, _ = LoadSite(dir, nil)
	if len(errs) != 1 || errs[0].Key != "feed.limit" || errs[0].Line != 2 {
		t.Fatalf("errors = %v", errs)
	}
}

func TestCleanRel(t *testing.T) {
	for in, want := range map[string]string{".": ".", "a/b/../c": "a/c", "./x": "x", "": "."} {
		got, err := CleanRel(in)
		if err != nil || got != want {
			t.Errorf("CleanRel(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"../x", "a/../../x", "/etc"} {
		if _, err := CleanRel(in); err == nil {
			t.Errorf("CleanRel(%q) want error", in)
		}
	}
}
