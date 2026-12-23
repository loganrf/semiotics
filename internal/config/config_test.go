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

func TestLoadEnvACME(t *testing.T) {
	base := map[string]string{
		"SEMIOTICS_DOMAIN":     "notes.example.com",
		"SEMIOTICS_REPO_URL":   "https://github.com/a/b.git",
		"SEMIOTICS_TLS_MODE":   "acme",
		"SEMIOTICS_ACME_EMAIL": "owner@example.com",
	}
	with := func(kv ...string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			if kv[i+1] == "" {
				delete(m, kv[i])
			} else {
				m[kv[i]] = kv[i+1]
			}
		}
		return m
	}
	e, errs := LoadEnv(lookupMap(base), ModeServe)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if e.TLSPort != 8443 || e.ACMEDirectory != DefaultACMEDirectory {
		t.Errorf("defaults: port %d, directory %q", e.TLSPort, e.ACMEDirectory)
	}
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{with("SEMIOTICS_ACME_EMAIL", ""), "SEMIOTICS_ACME_EMAIL is necessary"},
		{with("SEMIOTICS_ACME_EMAIL", "owner"), "not an email address"},
		{with("SEMIOTICS_DOMAIN", "notes.example.com:8443"), "without a port"},
		{with("SEMIOTICS_DOMAIN", "192.0.2.10"), "not an IP address"},
		{with("SEMIOTICS_DOMAIN", "localhost"), "public domain name"},
		{with("SEMIOTICS_SITE_SCHEME", "http"), "must be https"},
		{with("SEMIOTICS_TLS_PORT", "8080"), "two different ports"},
		{with("SEMIOTICS_TLS_PORT", "70000"), "not a valid TCP port"},
		{with("SEMIOTICS_ACME_DIRECTORY", "http://ca.example/dir"), "must be an https URL"},
	} {
		_, errs := LoadEnv(lookupMap(tc.env), ModeServe)
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), tc.want) {
			t.Errorf("env %v: errors %v, want one error with %q", tc.env, errs, tc.want)
		}
	}
}

func TestLoadEnvM4(t *testing.T) {
	base := map[string]string{"SEMIOTICS_DOMAIN": "notes.example.com", "SEMIOTICS_REPO_URL": "https://x/y.git"}
	e, errs := LoadEnv(lookupMap(base), ModeServe)
	if len(errs) != 0 || !e.GitLFS || !e.Incremental || e.LFSURL != "" {
		t.Fatalf("defaults (D13, D16): %+v %v", e, errs)
	}
	m := map[string]string{"SEMIOTICS_GIT_LFS": "maybe", "SEMIOTICS_LFS_URL": "http://lfs.example.com/x", "SEMIOTICS_INCREMENTAL": "no"}
	for k, v := range base {
		m[k] = v
	}
	if _, errs = LoadEnv(lookupMap(m), ModeServe); len(errs) != 3 {
		t.Fatalf("want 3 errors, got %v", errs)
	}
	m = map[string]string{"SEMIOTICS_GIT_LFS": "off", "SEMIOTICS_LFS_URL": "https://lfs.example.com/x/", "SEMIOTICS_INCREMENTAL": "false"}
	for k, v := range base {
		m[k] = v
	}
	e, errs = LoadEnv(lookupMap(m), ModeServe)
	if len(errs) != 0 || e.GitLFS || e.Incremental || e.LFSURL != "https://lfs.example.com/x" {
		t.Fatalf("%+v %v", e, errs)
	}
}

func TestLoadSiteBases(t *testing.T) {
	dir := t.TempDir()
	s, errs, _ := LoadSite(dir, nil)
	if len(errs) > 0 || !s.Features["bases"] || s.BasesPages != "referenced" || s.BasesMaxRows != 1000 {
		t.Fatalf("defaults: %v %v %q %d", errs, s.Features["bases"], s.BasesPages, s.BasesMaxRows)
	}
	os.WriteFile(filepath.Join(dir, SiteFile), []byte("features:\n  bases: false\nbases:\n  pages: none\n  max_rows: 50\n  private_properties: [email, phone]\n"), 0o644)
	s, errs, warns := LoadSite(dir, nil)
	if len(errs) > 0 || len(warns) > 0 || s.Features["bases"] || s.BasesPages != "none" || s.BasesMaxRows != 50 || len(s.BasesPrivateProperties) != 2 {
		t.Fatalf("values: %v %v %+v", errs, warns, s)
	}
	os.WriteFile(filepath.Join(dir, SiteFile), []byte("bases:\n  pages: all\n  max_rows: 0\n"), 0o644)
	if _, errs, _ = LoadSite(dir, nil); len(errs) != 2 {
		t.Fatalf("errors: %v", errs)
	}
}
