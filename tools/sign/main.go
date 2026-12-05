// Command sign writes an ED25519 signature file next to each release file,
// or checks these files with the release keys.
//
//	go run ./tools/sign -key-env NAME FILE...
//	go run ./tools/sign -verify FILE...
//
// With -key-env, the environment variable NAME holds the private key: the
// standard base64 of its 32-byte seed (as tools/keygen prints it). For each
// FILE it writes FILE.sig: one line with the standard base64 of the 64-byte
// signature of the file. Nothing is written when a file or the key is wrong.
//
// With -verify, it checks FILE.sig for each FILE with the public keys of
// internal/update/keys.go (update.PublicKeys: the primary and the backup
// key, never the test-only extra key), the check of the launcher's
// self-update. It prints one line for each file and exits 1 when one
// signature is not valid. The release workflow runs it after the signing,
// so a release that no launcher can update from is never published.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dontfreakout/dev-proxy/internal/update"
)

// releaseKeys returns the keys of -verify: primary, then backup. Tests
// replace it.
var releaseKeys = func() []ed25519.PublicKey { return update.PublicKeys }

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keyEnv := fs.String("key-env", "", "name of the environment variable with the base64 private key seed")
	verifyMode := fs.Bool("verify", false, "check FILE.sig of each FILE with the release keys of internal/update/keys.go")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: go run ./tools/sign -key-env NAME FILE...")
		fmt.Fprintln(stderr, "       go run ./tools/sign -verify FILE...")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "sign: "+format+"\n", a...)
		return 1
	}
	if *verifyMode {
		if *keyEnv != "" {
			fs.Usage()
			return fail("use -verify or -key-env, not both")
		}
		if fs.NArg() == 0 {
			return fail("no file to verify")
		}
		return verify(fs.Args(), releaseKeys(), stdout, stderr)
	}
	if *keyEnv == "" {
		fs.Usage()
		return fail("-key-env NAME is required")
	}
	if fs.NArg() == 0 {
		return fail("no file to sign")
	}
	key, err := privateKey(*keyEnv, getenv(*keyEnv))
	if err != nil {
		return fail("%v", err)
	}

	// Sign everything first, so that an unreadable file leaves no .sig.
	sigs := make([][]byte, fs.NArg())
	for i, f := range fs.Args() {
		data, err := os.ReadFile(f)
		if err != nil {
			return fail("%v", err)
		}
		sigs[i] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, data)) + "\n")
	}
	for i, f := range fs.Args() {
		if err := os.WriteFile(f+".sig", sigs[i], 0o644); err != nil {
			return fail("%v", err)
		}
		fmt.Fprintln(stdout, f+".sig")
	}
	return 0
}

// verify checks FILE.sig of each file with keys (primary, then backup), as
// the launcher's self-update does. It prints "ok   FILE (<key> key)" or
// "FAIL FILE: <reason>" for each file.
func verify(files []string, keys []ed25519.PublicKey, stdout, stderr io.Writer) int {
	names := []string{"primary", "backup"}
	failed := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		var sig []byte
		if err == nil {
			sig, err = os.ReadFile(f + ".sig")
		}
		if err != nil {
			fmt.Fprintf(stderr, "FAIL %s: %v\n", f, err)
			failed++
			continue
		}
		by := ""
		for i, k := range keys {
			if update.CheckSignature(data, sig, []ed25519.PublicKey{k}) == nil {
				by = fmt.Sprintf("key %d", i+1)
				if i < len(names) {
					by = names[i] + " key"
				}
				break
			}
		}
		if by == "" {
			fmt.Fprintf(stderr, "FAIL %s: %v\n", f, update.CheckSignature(data, sig, keys))
			failed++
			continue
		}
		fmt.Fprintf(stdout, "ok   %s (%s)\n", f, by)
	}
	if failed > 0 {
		fmt.Fprintf(stderr, "sign: %d of %d signatures do not verify with the release keys of internal/update/keys.go. "+
			"The secret RELEASE_SIGNING_KEY must be the private key of primaryKeyHex (placeholder keys verify nothing). "+
			"Launchers of this version could not self-update from this release.\n", failed, len(files))
		return 1
	}
	return 0
}

// privateKey reads the seed of the variable name. Its value never appears
// in a message.
func privateKey(name, value string) (ed25519.PrivateKey, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, fmt.Errorf("the environment variable %s is not set", name)
	}
	seed, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("%s is not valid base64 (want the base64 seed that tools/keygen prints)", name)
	}
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("%s holds %d bytes; want a %d-byte ED25519 seed", name, len(seed), ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
