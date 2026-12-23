package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func ed25519PEM(t *testing.T, passphrase string) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var b *pem.Block
	if passphrase != "" {
		b, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(passphrase))
	} else {
		b, err = ssh.MarshalPrivateKey(priv, "")
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(b))
}

func TestNormalizeSSHKey(t *testing.T) {
	key := ed25519PEM(t, "")
	oneLine := strings.ReplaceAll(strings.TrimSpace(key), "\n", `\n`)
	spaces := strings.ReplaceAll(strings.TrimSpace(key), "\n", " ")
	for name, v := range map[string]string{
		"pem":             key,
		"crlf":            strings.ReplaceAll(key, "\n", "\r\n"),
		"escaped":         oneLine,
		"escaped, quoted": `"` + oneLine + `"`,
		"spaces":          spaces,
		"base64":          base64.StdEncoding.EncodeToString([]byte(key)),
		"base64 wrapped":  wrap(base64.StdEncoding.EncodeToString([]byte(key)), 64),
		"indented":        "  " + strings.ReplaceAll(key, "\n", "\n  "),
	} {
		got, err := NormalizeSSHKey(v)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if string(got) != key {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, key)
		}
		if _, err := ssh.ParsePrivateKey(got); err != nil {
			t.Errorf("%s: parse: %v", name, err)
		}
	}
	for name, v := range map[string]string{
		"not base64":       "this is not a key",
		"base64, no pem":   base64.StdEncoding.EncodeToString([]byte("hello")),
		"no END on 1 line": "-----BEGIN OPENSSH PRIVATE KEY----- abc def",
	} {
		_, err := NormalizeSSHKey(v)
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if strings.Contains(err.Error(), v) {
			t.Errorf("%s: the error contains the value", name)
		}
	}
}

func wrap(s string, n int) string {
	var b strings.Builder
	for len(s) > n {
		b.WriteString(s[:n] + "\n")
		s = s[n:]
	}
	b.WriteString(s)
	return b.String()
}

func TestLoadEnvSSHKey(t *testing.T) {
	key := ed25519PEM(t, "")
	base := func() map[string]string {
		return map[string]string{
			"SEMIOTICS_DOMAIN":   "notes.example.com",
			"SEMIOTICS_REPO_URL": "git@github.com:a/b.git",
			"SEMIOTICS_SSH_KEY":  strings.ReplaceAll(key, "\n", `\n`),
		}
	}
	e, errs := LoadEnv(lookupMap(base()), ModeServe)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if string(e.SSHKey) != key || e.SSHKeyFile != "" {
		t.Fatalf("SSHKey = %q, SSHKeyFile = %q", e.SSHKey, e.SSHKeyFile)
	}

	// Errors. None of the messages may contain the key.
	secret := strings.Split(key, "\n")[1]
	enc := ed25519PEM(t, "pw")
	_, rsaPriv := rsaKey(t, 2048)
	cases := map[string]struct {
		change map[string]string
		want   string
	}{
		"and _FILE": {map[string]string{"SEMIOTICS_SSH_KEY_FILE": "/run/secrets/k"}, "CFG-1"},
		"not a key": {map[string]string{"SEMIOTICS_SSH_KEY": "-----BEGIN OPENSSH PRIVATE KEY-----\n" + secret + "\n-----END OPENSSH PRIVATE KEY-----"}, "not a valid private key"},
		"https URL": {map[string]string{"SEMIOTICS_REPO_URL": "https://github.com/a/b.git"}, "does not use SSH"},
		"no pass":   {map[string]string{"SEMIOTICS_SSH_KEY": enc}, "SEMIOTICS_SSH_KEY_PASSPHRASE"},
		"bad pass":  {map[string]string{"SEMIOTICS_SSH_KEY": enc, "SEMIOTICS_SSH_KEY_PASSPHRASE": "no"}, "not correct"},
		"RSA 2048":  {map[string]string{"SEMIOTICS_SSH_KEY": rsaPriv}, "3072"},
	}
	for name, c := range cases {
		m := base()
		for k, v := range c.change {
			m[k] = v
		}
		_, errs := LoadEnv(lookupMap(m), ModeServe)
		if len(errs) == 0 || !strings.Contains(errs[0].Error(), c.want) {
			t.Errorf("%s: want a first error with %q, got %v", name, c.want, errs)
			continue
		}
		if strings.Contains(fmt.Sprint(errs), secret) {
			t.Errorf("%s: the error contains the key", name)
		}
	}

	m := base()
	m["SEMIOTICS_SSH_KEY"] = enc
	m["SEMIOTICS_SSH_KEY_PASSPHRASE"] = "pw"
	if _, errs := LoadEnv(lookupMap(m), ModeServe); len(errs) != 0 {
		t.Fatalf("key with the correct passphrase: %v", errs)
	}
}

func rsaKey(t *testing.T, bits int) (ssh.PublicKey, string) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ssh.MarshalPrivateKey(k, "")
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := ssh.NewPublicKey(&k.PublicKey)
	return pub, string(pem.EncodeToMemory(b))
}

func TestCheckSSHKeyType(t *testing.T) {
	for _, c := range []struct {
		bits int
		ok   bool
	}{{2048, false}, {3072, true}} {
		pub, _ := rsaKey(t, c.bits)
		if err := CheckSSHKeyType(pub); (err == nil) != c.ok {
			t.Errorf("RSA %d bits: err = %v", c.bits, err)
		}
	}
	_, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	pub, _ := ssh.NewPublicKey(edPriv.Public())
	if err := CheckSSHKeyType(pub); err != nil {
		t.Errorf("Ed25519: %v", err)
	}
}
