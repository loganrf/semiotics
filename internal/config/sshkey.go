package config

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
)

// sshKey reads SEMIOTICS_SSH_KEY (section 6.3.1). The variable holds the
// private key itself, for secret stores that give environment variables and
// not files (for example Dockhand, Portainer, or a CI system).
// SEMIOTICS_SSH_KEY_FILE is its _FILE form (CFG-1).
func (r *reader) sshKey(keyFile string) []byte {
	v, ok := r.lookup("SEMIOTICS_SSH_KEY")
	if !ok || strings.TrimSpace(v) == "" {
		return nil
	}
	if keyFile != "" {
		r.fail("SEMIOTICS_SSH_KEY and SEMIOTICS_SSH_KEY_FILE both have a value: set only one (CFG-1)")
		return nil
	}
	pem, err := NormalizeSSHKey(v)
	if err != nil {
		r.fail("SEMIOTICS_SSH_KEY: %v", err)
		return nil
	}
	return pem
}

var (
	pemHeader = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]+-----`)
	pemFooter = regexp.MustCompile(`-----END [A-Z0-9 ]+-----`)
)

// NormalizeSSHKey converts the value of SEMIOTICS_SSH_KEY to a PEM block
// (KEY-2). It accepts:
//
//   - the PEM text, with line breaks (LF or CRLF);
//   - the PEM text on one line, with the two characters \n in place of each
//     line break, or with spaces in place of the line breaks;
//   - the base64 encoding of the PEM text.
//
// The error message never contains the value.
func NormalizeSSHKey(v string) ([]byte, error) {
	v = strings.TrimSpace(v)
	v = strings.Trim(v, `"'`)
	v = strings.TrimSpace(v)
	if !strings.Contains(v, "-----BEGIN") {
		b, err := base64.StdEncoding.DecodeString(stripSpace(v))
		if err != nil {
			return nil, errors.New("the value is not a PEM private key and not base64 of a PEM private key")
		}
		v = strings.TrimSpace(string(b))
		if !strings.Contains(v, "-----BEGIN") {
			return nil, errors.New("the base64 value does not contain a PEM private key")
		}
	}
	v = strings.ReplaceAll(v, `\r\n`, "\n")
	v = strings.ReplaceAll(v, `\n`, "\n")
	v = strings.ReplaceAll(v, "\r\n", "\n")
	v = strings.ReplaceAll(v, "\r", "\n")
	if !strings.Contains(v, "\n") {
		// The line breaks became spaces. Make the PEM block again.
		h := pemHeader.FindStringIndex(v)
		f := pemFooter.FindStringIndex(v)
		if h == nil || f == nil || f[0] < h[1] {
			return nil, errors.New("the PEM text has no BEGIN line or no END line")
		}
		body := strings.Fields(v[h[1]:f[0]])
		v = v[h[0]:h[1]] + "\n" + strings.Join(body, "\n") + "\n" + v[f[0]:f[1]]
	}
	var out bytes.Buffer
	for _, line := range strings.Split(v, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return out.Bytes(), nil
}

func stripSpace(s string) string {
	return strings.Map(func(c rune) rune {
		if c == ' ' || c == '\n' || c == '\r' || c == '\t' {
			return -1
		}
		return c
	}, s)
}

// checkSSHKey parses the key from SEMIOTICS_SSH_KEY at start-up (CFG-6, KEY-3).
func (r *reader) checkSSHKey(e *Env) {
	var (
		signer ssh.Signer
		err    error
	)
	if e.SSHKeyPassphrase != "" {
		signer, err = ssh.ParsePrivateKeyWithPassphrase(e.SSHKey, []byte(e.SSHKeyPassphrase))
	} else {
		signer, err = ssh.ParsePrivateKey(e.SSHKey)
	}
	var missing *ssh.PassphraseMissingError
	switch {
	case errors.As(err, &missing):
		r.fail("SEMIOTICS_SSH_KEY: the key has a passphrase: set SEMIOTICS_SSH_KEY_PASSPHRASE")
		return
	case errors.Is(err, x509.IncorrectPasswordError):
		r.fail("SEMIOTICS_SSH_KEY: SEMIOTICS_SSH_KEY_PASSPHRASE is not correct for the key")
		return
	case err != nil:
		// The message of the ssh package does not contain the key.
		r.fail("SEMIOTICS_SSH_KEY: the value is not a valid private key: %v", err)
		return
	}
	if err := CheckSSHKeyType(signer.PublicKey()); err != nil {
		r.fail("SEMIOTICS_SSH_KEY: %v", err)
	}
	if !IsSSHURL(e.RepoURL) && e.RepoURL != "" {
		r.fail("SEMIOTICS_SSH_KEY: the repository URL does not use SSH: use a git@host:path or ssh:// URL, or remove the key")
	}
}

// CheckSSHKeyType accepts Ed25519, ECDSA, and RSA keys with 3072 bits or more
// (spec section 6.2).
func CheckSSHKeyType(k ssh.PublicKey) error {
	switch t := k.Type(); {
	case t == ssh.KeyAlgoED25519, strings.HasPrefix(t, "ecdsa-sha2-"):
		return nil
	case t == ssh.KeyAlgoRSA:
		if ck, ok := k.(ssh.CryptoPublicKey); ok {
			if rk, ok := ck.CryptoPublicKey().(*rsa.PublicKey); ok && rk.N.BitLen() < 3072 {
				return fmt.Errorf("the RSA key has %d bits: use an RSA key with 3072 bits or more, or an Ed25519 key", rk.N.BitLen())
			}
		}
		return nil
	default:
		return fmt.Errorf("the key type %s is not supported: use Ed25519, ECDSA, or RSA", t)
	}
}
