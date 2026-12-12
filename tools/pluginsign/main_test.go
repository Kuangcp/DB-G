package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"testing"
)

func TestSignDataAndReadKey(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("plugin catalog")
	if !ed25519.Verify(pub, data, signData(data, priv, false)) {
		t.Fatal("raw signature does not verify")
	}
	sum := sha256.Sum256(data)
	if !ed25519.Verify(pub, sum[:], signData(data, priv, true)) {
		t.Fatal("digest signature does not verify")
	}
	got, err := readKey(base64.StdEncoding.EncodeToString(priv), "")
	if err != nil || !got.Equal(priv) {
		t.Fatalf("private key = %v, %v", got, err)
	}
	seed, err := readKey(base64.StdEncoding.EncodeToString(priv.Seed()), "")
	if err != nil || !seed.Equal(priv) {
		t.Fatalf("seed key = %v, %v", seed, err)
	}
}
