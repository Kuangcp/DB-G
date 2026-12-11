package plugin

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"testing"
)

func TestCatalogFetchDownloadAndSignatures(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	artifact := []byte("fake plugin package")
	sum := sha256.Sum256(artifact)
	artSig := ed25519.Sign(priv, sum[:])
	cat := Catalog{
		Version: 1,
		Plugins: []CatalogPlugin{{
			ID: "io.test.plugin", Name: "Test", Versions: []CatalogVersion{{
				Version: "1.0.0", Protocol: 1,
				Artifacts: []CatalogArtifact{{
					OS: runtime.GOOS, Arch: runtime.GOARCH,
					URL: "", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(artifact)),
					Signature: base64.StdEncoding.EncodeToString(artSig),
				}},
			}},
		}},
	}
	// URL 由 httptest server 填入。
	raw, _ := json.Marshal(cat)
	catSig := ed25519.Sign(priv, raw)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			_, _ = w.Write(raw)
		case "/catalog.json.sig":
			_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(catSig)))
		case "/plugin.dbgp":
			_, _ = w.Write(artifact)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Re-marshal with artifact URL and sign the final bytes.
	cat.Plugins[0].Versions[0].Artifacts[0].URL = srv.URL + "/plugin.dbgp"
	raw, _ = json.Marshal(cat)
	catSig = ed25519.Sign(priv, raw)

	client := NewCatalogClient(srv.URL + "/catalog.json")
	client.AllowHTTP = true
	client.TrustedKeys = []ed25519.PublicKey{pub}
	client.HTTPClient = srv.Client()
	got, err := client.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	p, v, art, ok := got.Pick("io.test.plugin", runtime.GOOS, runtime.GOARCH)
	if !ok || p.ID != "io.test.plugin" || v.Version != "1.0.0" || art.Size != int64(len(artifact)) {
		t.Fatalf("pick = %+v %+v %+v %v", p, v, art, ok)
	}
	file, err := client.Download(context.Background(), art, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(artifact) {
		t.Fatalf("artifact = %q", data)
	}

	// 错误目录签名必须拒绝。
	bad := NewCatalogClient(srv.URL + "/catalog.json")
	bad.AllowHTTP = true
	bad.TrustedKeys = []ed25519.PublicKey{pub}
	bad.HTTPClient = srv.Client()
	// 改掉服务器上的签名比较难，这里直接验证 verifySignature。
	if err := verifySignature(raw, []byte("bad"), bad.TrustedKeys); err == nil {
		t.Fatal("bad signature must fail")
	}
	if _, err := ParseTrustedKeys(base64.StdEncoding.EncodeToString(pub)); err != nil {
		t.Fatal(err)
	}
}
