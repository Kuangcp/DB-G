package plugin

import (
	"encoding/json"
	"os"
	"testing"
)

func TestOfficialTrustedKeys(t *testing.T) {
	keys := OfficialTrustedKeys()
	if len(keys) != 1 || len(keys[0]) != 32 {
		t.Fatalf("official keys = %d", len(keys))
	}
	if OfficialCatalogURL == "" || OfficialPublicKey == "" {
		t.Fatal("official catalog constants are empty")
	}
}

func TestOfficialKeyMatchesUpdateKey(t *testing.T) {
	data, err := os.ReadFile("../mygo.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Updates struct {
			PublicKey string `json:"publicKey"`
		} `json:"updates"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Updates.PublicKey != OfficialPublicKey {
		t.Fatalf("official plugin key %q != update key %q", OfficialPublicKey, cfg.Updates.PublicKey)
	}
}
