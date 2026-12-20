// Package gitsync gets the notes repository from the Git host (spec section 7)
// and reads file dates from the history (section 9.5).
package gitsync

import (
	"context"
	"crypto/rsa"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/osfs"
	git "github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitserver "github.com/go-git/go-git/v5/plumbing/transport/server"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func init() {
	// go-git starts the git binary for file:// URLs. The image has no git
	// binary (OPS-4), so serve file:// URLs in the process.
	client.InstallProtocol("file", gitserver.NewServer(fileLoader{osfs.New("")}))
}

// fileLoader opens the repository of a file:// URL. It accepts a bare
// repository and a folder with a .git folder.
type fileLoader struct{ base billy.Filesystem }

func (l fileLoader) Load(ep *transport.Endpoint) (storer.Storer, error) {
	fs, err := l.base.Chroot(ep.Path)
	if err != nil {
		return nil, err
	}
	if _, err := fs.Stat("objects"); err != nil {
		st, err := fs.Stat(".git")
		if err != nil || !st.IsDir() {
			return nil, transport.ErrRepositoryNotFound
		}
		if fs, err = fs.Chroot(".git"); err != nil {
			return nil, err
		}
	}
	if _, err := fs.Stat("HEAD"); err != nil {
		return nil, transport.ErrRepositoryNotFound
	}
	return filesystem.NewStorage(fs, cache.NewObjectLRUDefault()), nil
}

// Options configure a sync.
type Options struct {
	URL              string
	Branch           string // empty: the default branch of the remote
	SSHKeyFile       string
	SSHKeyPassphrase string
	HostKeyCheck     string // accept-new | strict
	KnownHostsFile   string // for strict
	StateKnownHosts  string // for accept-new, for example /data/state/known_hosts
	Username         string
	Token            string
	Depth            int
	Dir              string // working tree, for example /data/repo
}

// Result is the state after a sync.
type Result struct {
	Commit string
	Branch string
	Cloned bool
}

// Sync clones or fetches the branch and resets the working tree to the tip
// of the remote branch (SYNC-5, SYNC-6).
func Sync(ctx context.Context, o Options) (Result, error) {
	auth, err := o.auth()
	if err != nil {
		return Result{}, err
	}
	res := Result{}
	repo, err := git.PlainOpen(o.Dir)
	if err == nil {
		remote, rerr := repo.Remote("origin")
		if rerr != nil || len(remote.Config().URLs) == 0 || remote.Config().URLs[0] != o.URL {
			repo = nil // a clone of a different URL
		}
	} else {
		repo = nil
	}
	if repo == nil {
		if err := os.RemoveAll(o.Dir); err != nil {
			return res, fmt.Errorf("delete %s: %w", o.Dir, err)
		}
		co := &git.CloneOptions{
			URL:          o.URL,
			Auth:         auth,
			SingleBranch: true,
			Depth:        o.Depth,
			Tags:         git.NoTags,
		}
		if o.Branch != "" {
			co.ReferenceName = plumbing.NewBranchReferenceName(o.Branch)
		}
		repo, err = git.PlainCloneContext(ctx, o.Dir, false, co)
		if err != nil {
			os.RemoveAll(o.Dir)
			return res, explain("clone", err)
		}
		res.Cloned = true
	}
	branch := o.Branch
	if branch == "" {
		head, err := repo.Storer.Reference(plumbing.HEAD)
		if err != nil || head.Type() != plumbing.SymbolicReference {
			return res, fmt.Errorf("cannot find the default branch: set SEMIOTICS_REPO_BRANCH")
		}
		branch = head.Target().Short()
	}
	res.Branch = branch
	remoteRef := plumbing.NewRemoteReferenceName("origin", branch)
	if !res.Cloned {
		spec := gitconfig.RefSpec("+" + plumbing.NewBranchReferenceName(branch).String() + ":" + remoteRef.String())
		err = repo.FetchContext(ctx, &git.FetchOptions{
			RemoteName: "origin",
			RefSpecs:   []gitconfig.RefSpec{spec},
			Auth:       auth,
			Depth:      o.Depth,
			Force:      true,
			Tags:       git.NoTags,
		})
		if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
			return res, explain("fetch", err)
		}
	}
	ref, err := repo.Reference(remoteRef, true)
	if err != nil {
		if res.Cloned {
			head, herr := repo.Head()
			if herr != nil {
				return res, fmt.Errorf("branch %q not found", branch)
			}
			ref = head
		} else {
			return res, fmt.Errorf("branch %q not found on the remote", branch)
		}
	}
	wt, err := repo.Worktree()
	if err != nil {
		return res, err
	}
	// Point the local branch at the remote commit, then reset the working tree.
	local := plumbing.NewBranchReferenceName(branch)
	if err := repo.Storer.SetReference(plumbing.NewHashReference(local, ref.Hash())); err != nil {
		return res, err
	}
	if err := repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, local)); err != nil {
		return res, err
	}
	if err := wt.Reset(&git.ResetOptions{Commit: ref.Hash(), Mode: git.HardReset}); err != nil {
		return res, fmt.Errorf("reset the working tree: %w", err)
	}
	if err := wt.Clean(&git.CleanOptions{Dir: true}); err != nil {
		return res, fmt.Errorf("clean the working tree: %w", err)
	}
	res.Commit = ref.Hash().String()
	return res, nil
}

// explain makes the common errors clear (SYNC-10).
func explain(op string, err error) error {
	switch {
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed):
		return fmt.Errorf("%s: authentication failed: check the SSH key or the token: %w", op, err)
	case errors.Is(err, transport.ErrRepositoryNotFound):
		return fmt.Errorf("%s: repository not found, or no access: %w", op, err)
	case errors.Is(err, transport.ErrEmptyRemoteRepository):
		return fmt.Errorf("%s: the remote repository is empty", op)
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return fmt.Errorf("%s: host not found: %w", op, err)
	}
	return fmt.Errorf("%s: %w", op, err)
}

func isSSH(u string) bool {
	if strings.HasPrefix(u, "ssh://") {
		return true
	}
	if strings.Contains(u, "://") {
		return false
	}
	i := strings.Index(u, ":")
	return i > 0 && !strings.Contains(u[:i], "/")
}

func (o Options) auth() (transport.AuthMethod, error) {
	if isSSH(o.URL) {
		if o.SSHKeyFile == "" {
			return nil, fmt.Errorf("the repository URL uses SSH, but there is no SSH key: set SEMIOTICS_SSH_KEY_FILE")
		}
		ep, err := transport.NewEndpoint(o.URL)
		if err != nil {
			return nil, err
		}
		user := ep.User
		if user == "" {
			user = "git"
		}
		// CFG-3: go-git reads the key with any file mode.
		pk, err := gitssh.NewPublicKeysFromFile(user, o.SSHKeyFile, o.SSHKeyPassphrase)
		if err != nil {
			return nil, fmt.Errorf("read the SSH key %s: %w", o.SSHKeyFile, err)
		}
		if err := checkKeyType(pk.Signer.PublicKey()); err != nil {
			return nil, fmt.Errorf("SSH key %s: %w", o.SSHKeyFile, err)
		}
		port := ep.Port
		if port == 0 {
			port = 22
		}
		cb, algos, err := hostKeyCheck(o, net.JoinHostPort(ep.Host, fmt.Sprint(port)))
		if err != nil {
			return nil, err
		}
		pk.HostKeyCallback = cb
		pk.HostKeyAlgorithms = algos
		return pk, nil
	}
	if strings.HasPrefix(o.URL, "https://") || strings.HasPrefix(o.URL, "http://") {
		if o.Token == "" {
			return nil, nil
		}
		return &githttp.BasicAuth{Username: o.Username, Password: o.Token}, nil
	}
	return nil, nil
}

// checkKeyType accepts Ed25519, ECDSA, and RSA keys with 3072 bits or more
// (spec section 6.2).
func checkKeyType(k ssh.PublicKey) error {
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

var knownHostsMu sync.Mutex

// hostKeyCheck applies section 7.2.
func hostKeyCheck(o Options, hostport string) (ssh.HostKeyCallback, []string, error) {
	if o.HostKeyCheck == "strict" {
		db, err := gitssh.NewKnownHostsDb(o.KnownHostsFile)
		if err != nil {
			return nil, nil, fmt.Errorf("read %s: %w", o.KnownHostsFile, err)
		}
		return wrapKeyError(db.HostKeyCallback()), db.HostKeyAlgorithms(hostport), nil
	}
	path := o.StateKnownHosts
	if path == "" {
		return nil, nil, fmt.Errorf("no file for the recorded host keys")
	}
	if _, err := os.Stat(path); err == nil {
		db, err := gitssh.NewKnownHostsDb(path)
		if err == nil {
			if algos := db.HostKeyAlgorithms(hostport); len(algos) > 0 {
				return wrapKeyError(db.HostKeyCallback()), algos, nil
			}
		}
	}
	return recordHostKey(path), nil, nil
}

// wrapKeyError makes a changed host key clear (SYNC-4).
func wrapKeyError(cb ssh.HostKeyCallback) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := cb(hostname, remote, key)
		var ke *knownhosts.KeyError
		if errors.As(err, &ke) && len(ke.Want) > 0 {
			return fmt.Errorf("the host key of %s changed: semiotics does not connect (SYNC-4); if the change is expected, delete the line for this host in the known_hosts file", hostname)
		}
		if errors.As(err, &ke) {
			return fmt.Errorf("the host key of %s is not in the known_hosts file", hostname)
		}
		return err
	}
}

// recordHostKey trusts the key of the first connection and records it
// (accept-new). Later connections must agree with the recorded key.
func recordHostKey(path string) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		knownHostsMu.Lock()
		defer knownHostsMu.Unlock()
		if _, err := os.Stat(path); err == nil {
			cb, err := knownhosts.New(path)
			if err == nil {
				err = cb(hostname, remote, key)
				if err == nil {
					return nil
				}
				var ke *knownhosts.KeyError
				if errors.As(err, &ke) && len(ke.Want) > 0 {
					return wrapKeyError(func(string, net.Addr, ssh.PublicKey) error { return err })(hostname, remote, key)
				}
			}
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = f.WriteString(knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key) + "\n")
		return err
	}
}
