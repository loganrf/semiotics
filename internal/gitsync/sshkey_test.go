package gitsync

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loganrf/semiotics/internal/config"
	"golang.org/x/crypto/ssh"
)

// sshGitServer serves git-upload-pack over SSH for one client key.
func sshGitServer(t *testing.T, clientKey ssh.PublicKey, repoRoot string) string {
	t.Helper()
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(k.Marshal(), clientKey.Marshal()) {
				return nil, nil
			}
			return nil, fmt.Errorf("unknown key")
		},
	}
	cfg.AddHostKey(hostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSSH(c, cfg, repoRoot)
		}
	}()
	return ln.Addr().String()
}

func serveSSH(c net.Conn, cfg *ssh.ServerConfig, repoRoot string) {
	defer c.Close()
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		ch, in, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			defer ch.Close()
			for req := range in {
				if req.Type != "exec" {
					req.Reply(false, nil)
					continue
				}
				cmdline := string(req.Payload[4:])
				req.Reply(true, nil)
				f := strings.Fields(cmdline)
				status := uint32(1)
				if len(f) == 2 && f[0] == "git-upload-pack" {
					path := filepath.Join(repoRoot, strings.Trim(f[1], "'/"))
					cmd := exec.Command("git", "upload-pack", path)
					cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
					if cmd.Run() == nil {
						status = 0
					}
				}
				var b [4]byte
				binary.BigEndian.PutUint32(b[:], status)
				ch.SendRequest("exit-status", false, b[:])
				return
			}
		}()
	}
}

// TestSyncSSHKeyFromEnv clones over SSH with a key from SEMIOTICS_SSH_KEY
// (KEY-1). The value has \n escapes, as a one-line secret store gives it.
func TestSyncSSHKeyFromEnv(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git binary")
	}
	base := t.TempDir()
	src := filepath.Join(base, "srv", "notes.git")
	os.MkdirAll(src, 0o755)
	run(t, src, nil, "init", "-q", "-b", "main")
	want := commit(t, src, "2024-01-01T10:00:00Z", "one", map[string]string{"a.md": "A"})

	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := ssh.NewSignerFromKey(priv)
	addr := sshGitServer(t, signer.PublicKey(), filepath.Join(base, "srv"))

	env := strings.ReplaceAll(string(pem.EncodeToMemory(block)), "\n", `\n`)
	key, err := config.NormalizeSSHKey(env)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{
		URL:             "ssh://git@" + addr + "/notes.git",
		SSHKey:          key,
		HostKeyCheck:    "accept-new",
		StateKnownHosts: filepath.Join(base, "known_hosts"),
		Dir:             filepath.Join(base, "repo"),
	}
	res, err := Sync(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if res.Commit != want {
		t.Fatalf("commit = %s, want %s", res.Commit, want)
	}
	if b, _ := os.ReadFile(filepath.Join(o.Dir, "a.md")); string(b) != "A" {
		t.Fatalf("a.md = %q", b)
	}

	// A different key is refused, and the error does not contain the key.
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	ob, _ := ssh.MarshalPrivateKey(other, "")
	o.SSHKey = pem.EncodeToMemory(ob)
	o.Dir = filepath.Join(base, "repo2")
	_, err = Sync(context.Background(), o)
	if err == nil {
		t.Fatal("sync with a wrong key: no error")
	}
	if line := strings.Split(string(o.SSHKey), "\n")[1]; strings.Contains(err.Error(), line) {
		t.Fatal("the error contains the key")
	}
}
