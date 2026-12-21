// Package config reads the environment variables (spec section 6.2) and the
// repository configuration file semiotics.yml (spec section 6.4).
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Mode selects the variables that a command needs.
type Mode int

const (
	// ModeServe is the full service. It needs the repository variables.
	ModeServe Mode = iota
	// ModeLocal is build, check, and preview. They read a local folder.
	ModeLocal
)

// Env holds the values of the environment variables.
type Env struct {
	Domain      string
	Scheme      string
	ContentRoot string // empty: not set
	HomeNote    string // empty: not set
	ThemePath   string // empty: not set

	RepoURL          string
	Branch           string
	SSHKeyFile       string
	SSHKey           []byte // PEM from SEMIOTICS_SSH_KEY (section 6.3.1); nil: not set
	SSHKeyPassphrase string
	HostKeyCheck     string
	KnownHostsFile   string
	RepoUsername     string
	RepoToken        string
	GitDepth         int
	GitLFS           bool   // SEMIOTICS_GIT_LFS=on (section 7.5)
	LFSURL           string // empty: automatic (LFS-3)

	Port           int
	TLSMode        string
	TLSPort        int
	ACMEEmail      string
	ACMEDirectory  string
	CSP            string
	CSPSet         bool
	AccessLog      bool
	TrustedProxies []netip.Prefix

	WebhookSecret string
	PollInterval  time.Duration
	Debounce      time.Duration

	Strict      bool
	Incremental bool // section 14.7
	Retention   int
	DataDir     string
	AdminToken  string
	LogLevel    string
	LogFormat   string
}

// DefaultACMEDirectory is the ACME directory of Let's Encrypt.
const DefaultACMEDirectory = "https://acme-v02.api.letsencrypt.org/directory"

// DefaultSSHKeyFile is the default container path of the SSH key.
const DefaultSSHKeyFile = "/run/secrets/semiotics_ssh_key"

// BaseURL returns scheme://domain without a final slash.
func (e *Env) BaseURL() string {
	return e.Scheme + "://" + e.Domain
}

// Lookup returns the value of an environment variable and true if it is set.
type Lookup func(string) (string, bool)

// LoadEnv reads the environment variables. It returns all problems it finds
// (CFG-7), not only the first.
func LoadEnv(lookup Lookup, mode Mode) (*Env, []error) {
	r := &reader{lookup: lookup}
	e := &Env{}

	e.Domain = r.str("SEMIOTICS_DOMAIN", "")
	if mode == ModeLocal && e.Domain == "" {
		e.Domain = "localhost"
	}
	e.Scheme = r.str("SEMIOTICS_SITE_SCHEME", "https")
	if mode == ModeLocal && !r.isSet("SEMIOTICS_SITE_SCHEME") {
		e.Scheme = "http"
	}
	e.ContentRoot = r.str("SEMIOTICS_CONTENT_ROOT", "")
	e.HomeNote = r.str("SEMIOTICS_HOME_NOTE", "")
	e.ThemePath = r.str("SEMIOTICS_THEME_PATH", "")

	e.RepoURL = r.str("SEMIOTICS_REPO_URL", "")
	e.Branch = r.str("SEMIOTICS_REPO_BRANCH", "")
	e.SSHKeyFile = r.str("SEMIOTICS_SSH_KEY_FILE", "")
	e.SSHKey = r.sshKey(e.SSHKeyFile)
	e.SSHKeyPassphrase = r.secret("SEMIOTICS_SSH_KEY_PASSPHRASE")
	e.HostKeyCheck = r.str("SEMIOTICS_SSH_HOST_KEY_CHECK", "accept-new")
	e.KnownHostsFile = r.str("SEMIOTICS_SSH_KNOWN_HOSTS_FILE", "")
	e.RepoUsername = r.str("SEMIOTICS_REPO_USERNAME", "git")
	e.RepoToken = r.secret("SEMIOTICS_REPO_TOKEN")
	e.GitDepth = r.integer("SEMIOTICS_GIT_DEPTH", 0)
	switch v := strings.ToLower(r.str("SEMIOTICS_GIT_LFS", "on")); v {
	case "on":
		e.GitLFS = true
	case "off":
	default:
		r.fail("SEMIOTICS_GIT_LFS: %q must be on or off", v)
	}
	e.LFSURL = strings.TrimSuffix(r.str("SEMIOTICS_LFS_URL", ""), "/")

	e.Port = r.integer("SEMIOTICS_PORT", 8080)
	e.TLSMode = r.str("SEMIOTICS_TLS_MODE", "off")
	e.TLSPort = r.integer("SEMIOTICS_TLS_PORT", 8443)
	e.ACMEEmail = r.str("SEMIOTICS_ACME_EMAIL", "")
	e.ACMEDirectory = r.str("SEMIOTICS_ACME_DIRECTORY", DefaultACMEDirectory)
	e.CSP, e.CSPSet = r.lookup("SEMIOTICS_CSP")
	e.CSP = strings.TrimSpace(e.CSP)
	e.AccessLog = r.boolean("SEMIOTICS_ACCESS_LOG", false)
	e.TrustedProxies = r.prefixes("SEMIOTICS_TRUSTED_PROXIES")

	e.WebhookSecret = r.secret("SEMIOTICS_WEBHOOK_SECRET")
	e.PollInterval = r.duration("SEMIOTICS_POLL_INTERVAL", 5*time.Minute)
	e.Debounce = r.duration("SEMIOTICS_DEBOUNCE", 2*time.Second)

	e.Strict = r.boolean("SEMIOTICS_STRICT", false)
	e.Incremental = r.boolean("SEMIOTICS_INCREMENTAL", true)
	e.Retention = r.integer("SEMIOTICS_BUILD_RETENTION", 3)
	e.DataDir = r.str("SEMIOTICS_DATA_DIR", "/data")
	e.AdminToken = r.secret("SEMIOTICS_ADMIN_TOKEN")
	e.LogLevel = r.str("SEMIOTICS_LOG_LEVEL", "info")
	e.LogFormat = r.str("SEMIOTICS_LOG_FORMAT", "text")

	r.check(e, mode)
	return e, r.errs
}

type reader struct {
	lookup Lookup
	errs   []error
}

func (r *reader) fail(format string, args ...any) {
	r.errs = append(r.errs, fmt.Errorf(format, args...))
}

func (r *reader) isSet(name string) bool {
	v, ok := r.lookup(name)
	return ok && strings.TrimSpace(v) != ""
}

func (r *reader) str(name, def string) string {
	v, ok := r.lookup(name)
	v = strings.TrimSpace(v)
	if !ok || v == "" {
		return def
	}
	return v
}

// secret reads <NAME> or <NAME>_FILE (section 6.3).
func (r *reader) secret(name string) string {
	v, okV := r.lookup(name)
	f, okF := r.lookup(name + "_FILE")
	okV = okV && v != ""
	okF = okF && strings.TrimSpace(f) != ""
	if okV && okF {
		r.fail("%s and %s_FILE both have a value: set only one (CFG-1)", name, name)
		return ""
	}
	if okF {
		b, err := os.ReadFile(strings.TrimSpace(f))
		if err != nil {
			r.fail("%s_FILE: cannot read the file: %v", name, errors.Unwrap(err))
			return ""
		}
		s := string(b)
		s = strings.TrimSuffix(s, "\n")
		s = strings.TrimSuffix(s, "\r")
		return s
	}
	return v
}

func (r *reader) integer(name string, def int) int {
	v := r.str(name, "")
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		r.fail("%s: %q is not an integer", name, v)
		return def
	}
	return n
}

func (r *reader) boolean(name string, def bool) bool {
	v := r.str(name, "")
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		r.fail("%s: %q is not true or false", name, v)
		return def
	}
	return b
}

func (r *reader) duration(name string, def time.Duration) time.Duration {
	v := r.str(name, "")
	if v == "" {
		return def
	}
	if v == "0" {
		return 0
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		r.fail("%s: %q is not a duration (examples: 90s, 5m, 1h)", name, v)
		return def
	}
	return d
}

func (r *reader) prefixes(name string) []netip.Prefix {
	v := r.str(name, "")
	if v == "" {
		return nil
	}
	var out []netip.Prefix
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := netip.ParsePrefix(part)
		if err != nil {
			a, err2 := netip.ParseAddr(part)
			if err2 != nil {
				r.fail("%s: %q is not a CIDR range", name, part)
				continue
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		out = append(out, p.Masked())
	}
	return out
}

func (r *reader) check(e *Env, mode Mode) {
	// Domain: a host name, with an optional port. No scheme, no path.
	if e.Domain == "" {
		r.fail("SEMIOTICS_DOMAIN is mandatory: set it to the host name of the site, for example notes.example.com")
	} else if strings.Contains(e.Domain, "/") || strings.Contains(e.Domain, "://") {
		r.fail("SEMIOTICS_DOMAIN: %q must be a host name without a scheme or a path", e.Domain)
	} else {
		host := e.Domain
		if h, p, err := net.SplitHostPort(e.Domain); err == nil {
			host = h
			if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
				r.fail("SEMIOTICS_DOMAIN: %q has a port that is not valid", e.Domain)
			}
		}
		if !validHost(host) {
			r.fail("SEMIOTICS_DOMAIN: %q is not a valid host name", e.Domain)
		}
	}
	if e.Scheme != "http" && e.Scheme != "https" {
		r.fail("SEMIOTICS_SITE_SCHEME: %q must be http or https", e.Scheme)
	}
	if e.HostKeyCheck != "accept-new" && e.HostKeyCheck != "strict" {
		r.fail("SEMIOTICS_SSH_HOST_KEY_CHECK: %q must be accept-new or strict", e.HostKeyCheck)
	}
	if e.GitDepth < 0 {
		r.fail("SEMIOTICS_GIT_DEPTH: must be 0 (full history) or a positive number")
	}
	if e.LFSURL != "" {
		if u, err := url.Parse(e.LFSURL); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			r.fail("SEMIOTICS_LFS_URL: %q must be an https URL without a user name or a password (LFS-6)", RedactURL(e.LFSURL))
		}
	}
	if e.Port < 1 || e.Port > 65535 {
		r.fail("SEMIOTICS_PORT: %d is not a valid TCP port", e.Port)
	}
	switch e.TLSMode {
	case "off":
	case "acme":
		r.checkACME(e)
	default:
		r.fail("SEMIOTICS_TLS_MODE: %q must be off or acme", e.TLSMode)
	}
	if e.PollInterval != 0 && e.PollInterval < 30*time.Second {
		r.fail("SEMIOTICS_POLL_INTERVAL: %s is less than the minimum 30s (use 0 to stop the poll timer)", e.PollInterval)
	}
	if e.Debounce > 30*time.Second {
		r.fail("SEMIOTICS_DEBOUNCE: %s is more than the maximum 30s", e.Debounce)
	}
	if e.Retention < 2 {
		r.fail("SEMIOTICS_BUILD_RETENTION: %d is less than the minimum 2", e.Retention)
	}
	switch e.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		r.fail("SEMIOTICS_LOG_LEVEL: %q must be debug, info, warn, or error", e.LogLevel)
	}
	if e.LogFormat != "text" && e.LogFormat != "json" {
		r.fail("SEMIOTICS_LOG_FORMAT: %q must be text or json", e.LogFormat)
	}
	if mode != ModeServe {
		return
	}
	if e.RepoURL == "" {
		r.fail("SEMIOTICS_REPO_URL is mandatory: set it to the clone URL of the notes repository")
	} else if err := CheckRepoURL(e.RepoURL); err != nil {
		r.fail("SEMIOTICS_REPO_URL: %v", err)
	}
	if e.HostKeyCheck == "strict" && e.KnownHostsFile == "" && IsSSHURL(e.RepoURL) {
		r.fail("SEMIOTICS_SSH_KNOWN_HOSTS_FILE is necessary when SEMIOTICS_SSH_HOST_KEY_CHECK is strict")
	}
	if e.SSHKey != nil {
		r.checkSSHKey(e)
	} else if e.SSHKeyFile == "" {
		if _, err := os.Stat(DefaultSSHKeyFile); err == nil {
			e.SSHKeyFile = DefaultSSHKeyFile
		}
	}
	if e.SSHKeyFile != "" {
		if _, err := os.Stat(e.SSHKeyFile); err != nil {
			r.fail("SEMIOTICS_SSH_KEY_FILE: cannot read %s", e.SSHKeyFile)
		}
	}
	if !strings.HasPrefix(e.DataDir, "/") {
		r.fail("SEMIOTICS_DATA_DIR: %q must be an absolute container path", e.DataDir)
	}
}

// checkACME checks the values for TLS mode acme (section 15.1).
func (r *reader) checkACME(e *Env) {
	if e.ACMEEmail == "" {
		r.fail("SEMIOTICS_ACME_EMAIL is necessary when SEMIOTICS_TLS_MODE is acme")
	} else if at := strings.Index(e.ACMEEmail, "@"); at < 1 || at == len(e.ACMEEmail)-1 || strings.ContainsAny(e.ACMEEmail, " ,<>") {
		r.fail("SEMIOTICS_ACME_EMAIL: %q is not an email address", e.ACMEEmail)
	}
	if e.TLSPort < 1 || e.TLSPort > 65535 {
		r.fail("SEMIOTICS_TLS_PORT: %d is not a valid TCP port", e.TLSPort)
	} else if e.TLSPort == e.Port {
		r.fail("SEMIOTICS_TLS_PORT: %d is also SEMIOTICS_PORT: use two different ports", e.TLSPort)
	}
	if e.Scheme != "https" {
		r.fail("SEMIOTICS_SITE_SCHEME: must be https when SEMIOTICS_TLS_MODE is acme")
	}
	if e.Domain != "" && validHost(e.Domain) {
		if _, err := netip.ParseAddr(strings.Trim(e.Domain, "[]")); err == nil {
			r.fail("SEMIOTICS_DOMAIN: TLS mode acme needs a domain name, not an IP address")
		} else if !strings.Contains(strings.Trim(e.Domain, "."), ".") {
			r.fail("SEMIOTICS_DOMAIN: TLS mode acme needs a public domain name, for example notes.example.com")
		}
	} else if strings.Contains(e.Domain, ":") && !strings.Contains(e.Domain, "/") {
		r.fail("SEMIOTICS_DOMAIN: TLS mode acme needs a domain without a port")
	}
	if u, err := url.Parse(e.ACMEDirectory); err != nil || u.Scheme != "https" || u.Host == "" {
		r.fail("SEMIOTICS_ACME_DIRECTORY: %q must be an https URL", e.ACMEDirectory)
	}
}

func validHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	if _, err := netip.ParseAddr(strings.Trim(h, "[]")); err == nil {
		return true
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for i, c := range label {
			ok := c == '-' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
			if !ok || (c == '-' && (i == 0 || i == len(label)-1)) {
				return false
			}
		}
	}
	return true
}

// IsSSHURL tells if a clone URL uses SSH.
func IsSSHURL(u string) bool {
	if strings.HasPrefix(u, "ssh://") {
		return true
	}
	if strings.Contains(u, "://") {
		return false
	}
	// scp form: [user@]host:path
	at := strings.Index(u, ":")
	return at > 0 && !strings.Contains(u[:at], "/")
}

// CheckRepoURL refuses URLs with a password or a token (SYNC-2) and unknown schemes.
func CheckRepoURL(raw string) error {
	if IsSSHURL(raw) && !strings.HasPrefix(raw, "ssh://") {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("the URL is not valid")
	}
	switch u.Scheme {
	case "https", "http", "ssh", "file":
	default:
		return fmt.Errorf("scheme %q is not supported (use ssh, https, or file)", u.Scheme)
	}
	if u.User != nil {
		if _, has := u.User.Password(); has {
			return fmt.Errorf("the URL must not contain a password or a token: use SEMIOTICS_REPO_TOKEN (SYNC-2)")
		}
		if u.Scheme == "https" || u.Scheme == "http" {
			return fmt.Errorf("the URL must not contain credentials: use SEMIOTICS_REPO_USERNAME and SEMIOTICS_REPO_TOKEN (SYNC-2)")
		}
	}
	return nil
}

// RedactURL removes credentials from a URL for logs (LOG-4).
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	if _, has := u.User.Password(); has {
		u.User = url.UserPassword(u.User.Username(), "REDACTED")
	}
	return u.String()
}

// OSLookup reads the process environment.
func OSLookup(name string) (string, bool) { return os.LookupEnv(name) }
