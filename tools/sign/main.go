// Command sign writes an ED25519 signature file next to each release file.
//
//	go run ./tools/sign -key-env NAME FILE...
//
// The environment variable NAME holds the private key: the standard base64
// of its 32-byte seed (as tools/keygen prints it). For each FILE it writes
// FILE.sig: one line with the standard base64 of the 64-byte signature of
// the file. The launcher's self-update checks these files with the public
// keys of internal/update/keys.go. Nothing is written when a file or the
// key is wrong.
package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sign", flag.ContinueOnError)
	fs.SetOutput(stderr)
	keyEnv := fs.String("key-env", "", "name of the environment variable with the base64 private key seed")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: go run ./tools/sign -key-env NAME FILE...")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "sign: "+format+"\n", a...)
		return 1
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
