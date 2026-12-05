// Command keygen prints a new ED25519 key pair for the release signatures.
//
//	go run ./tools/keygen
//
// Standard output has two lines:
//
//	PRIVATE_KEY_SEED_BASE64=<standard base64 of the 32-byte seed>
//	PUBLIC_KEY_HEX=<hex of the 32-byte public key>
//
// Keep the private key secret: the primary one is the secret of the release
// workflow (tools/sign reads it from an environment variable), the backup
// one stays offline. The public key goes into internal/update/keys.go.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(run(os.Stdout, os.Stderr))
}

func run(stdout, stderr io.Writer) int {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Fprintf(stderr, "keygen: %v\n", err)
		return 1
	}
	fmt.Fprintln(stderr, "Keep the private key secret (a CI secret or offline). Put the public key into internal/update/keys.go.")
	fmt.Fprintf(stdout, "PRIVATE_KEY_SEED_BASE64=%s\n", base64.StdEncoding.EncodeToString(priv.Seed()))
	fmt.Fprintf(stdout, "PUBLIC_KEY_HEX=%s\n", hex.EncodeToString(pub))
	return 0
}
