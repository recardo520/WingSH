// Command release builds and signs GitHub release assets. The private seed
// stays outside the checkout and is never passed to a child process.
package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"wingsh/internal/platform"
	"wingsh/internal/protocol"
	"wingsh/internal/update"
)

const output = "bin/releases"

func main() {
	key := flag.String("key", "", "private seed file outside the repository")
	generate := flag.Bool("generate-key", false, "create a new private seed and print its public key")
	repo := flag.String("repo", "", "public GitHub owner/repository")
	notes := flag.String("notes", "", "UTF-8 release notes file")
	target := flag.String("target", "", "build these targets before signing, e.g. darwin/arm64,windows/amd64")
	draft := flag.Bool("draft", false, "use gh to create a draft for an existing remote version tag")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "go run ./tools/release -key PATH -generate-key | -repo OWNER/REPO -notes FILE [-target TARGETS] [-draft] [additional packages...]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if err := run(*key, *generate, *repo, *notes, *target, *draft, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func privateKey(path string, generate bool) (ed25519.PrivateKey, error) {
	if path == "" {
		return nil, errors.New("-key is required")
	}
	root, err := filepath.Abs(".")
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	if rel, err := filepath.Rel(root, dir); err == nil && filepath.IsLocal(rel) {
		return nil, errors.New("keep the signing key outside the repository")
	}
	if generate {
		_, key, err := ed25519.GenerateKey(nil)
		if err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		// Windows ignores the Unix mode passed to OpenFile. Limit its ACL before writing the seed.
		if runtime.GOOS == "windows" {
			if err = platform.RestrictPrivatePath(path, false); err != nil {
				return nil, errors.Join(err, f.Close(), os.Remove(path))
			}
		}
		_, err = f.Write(key.Seed())
		return key, errors.Join(err, f.Close())
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != ed25519.SeedSize || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, errors.New("expected a private 32-byte Ed25519 seed file (mode 0600)")
	}
	seed, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("invalid seed")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func run(path string, generate bool, repo, notesFile, targets string, draft bool, files []string) error {
	if generate && (repo != "" || notesFile != "" || targets != "" || draft || len(files) != 0) {
		return errors.New("generate the key separately before creating a release")
	}
	key, err := privateKey(path, generate)
	if err != nil {
		return err
	}
	pub := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	if generate {
		fmt.Println(pub)
		return nil
	}
	if _, err = update.PublicKey(repo, pub); err != nil {
		return err
	}
	if targets == "" && len(files) == 0 {
		return errors.New("specify -target or explicit package paths")
	}
	notes, err := os.ReadFile(notesFile)
	if err != nil {
		return err
	}
	if !utf8.Valid(notes) || len(bytes.TrimSpace(notes)) == 0 || len(notes) > 48<<10 {
		return errors.New("provide UTF-8 release notes (1–49152 bytes)")
	}
	if draft {
		if _, err = exec.LookPath("gh"); err != nil {
			return err
		}
	}
	version := protocol.AppVersion
	if targets != "" {
		cmd := exec.Command("go", "run", "./tools/build", "-target", targets, "-update-repo", repo, "-update-public-key", pub)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err = cmd.Run(); err != nil {
			return err
		}
		for _, target := range strings.Split(targets, ",") {
			platform, arch, _ := strings.Cut(strings.TrimSpace(target), "/")
			for _, name := range update.Names(version, platform, arch) {
				files = append(files, filepath.Join(output, name))
			}
		}
	}
	m := update.Manifest{Version: version, Repository: repo, Notes: string(notes)}
	for _, file := range files {
		a, err := update.Inspect(file)
		if err != nil {
			return err
		}
		m.Assets = append(m.Assets, a)
	}
	data, err := m.Sign(key)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(output, 0755); err != nil {
		return err
	}
	manifest := filepath.Join(output, update.ManifestName)
	f, err := os.CreateTemp(output, ".signed-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), manifest); err != nil {
		return err
	}
	fmt.Printf("%s v%s: %s\n%s\n", repo, version, manifest, strings.Join(files, "\n"))
	if !draft {
		return nil
	}
	args := []string{"release", "create", "v" + version, "--draft", "--verify-tag", "--repo", repo, "--notes-file", "-", "--title", "WingSH " + version, "--", manifest}
	cmd := exec.Command("gh", append(args, files...)...)
	cmd.Stdin = bytes.NewReader(notes)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
