// Command pluginsign signs a plugin catalog or .dbgp artifact with an
// Ed25519 release key.
//
// The catalog signature is over the raw catalog bytes and is published next
// to the catalog as <catalog>.sig. Artifact signatures are over the SHA-256
// digest and go into the catalog's "signature" field. Both are base64.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"strings"
)

func main() {
	keyText := flag.String("key", "", "base64 Ed25519 private key (or use -key-file)")
	keyFile := flag.String("key-file", "", "file containing the base64 Ed25519 private key")
	in := flag.String("in", "", "file to sign")
	out := flag.String("out", "", "signature output file (default stdout)")
	digest := flag.Bool("digest", false, "sign sha256(input) instead of the raw bytes (artifact signatures)")
	flag.Parse()
	if *in == "" {
		fmt.Fprintln(os.Stderr, "pluginsign: -in is required")
		os.Exit(2)
	}
	if *keyText == "" && *keyFile == "" {
		fmt.Fprintln(os.Stderr, "pluginsign: -key or -key-file is required")
		os.Exit(2)
	}
	key, err := readKey(*keyText, *keyFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pluginsign:", err)
		os.Exit(1)
	}
	data, err := os.ReadFile(*in)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pluginsign:", err)
		os.Exit(1)
	}
	sig := signData(data, key, *digest)
	encoded := base64.StdEncoding.EncodeToString(sig)
	if *out == "" {
		fmt.Println(encoded)
		return
	}
	if err := os.WriteFile(*out, []byte(encoded+"\n"), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "pluginsign:", err)
		os.Exit(1)
	}
}

func signData(data []byte, key ed25519.PrivateKey, digest bool) []byte {
	message := data
	if digest {
		sum := sha256.Sum256(data)
		message = sum[:]
	}
	return ed25519.Sign(key, message)
}

func readKey(text, path string) (ed25519.PrivateKey, error) {
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		text = string(b)
	}
	text = strings.TrimSpace(text)
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, fmt.Errorf("private key is not base64: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	default:
		return nil, fmt.Errorf("private key is %d bytes, want %d or %d", len(raw), ed25519.SeedSize, ed25519.PrivateKeySize)
	}
}
