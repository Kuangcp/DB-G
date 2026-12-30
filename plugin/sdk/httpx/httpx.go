// Package httpx 提供 REST 类 sidecar 插件共用的 HTTP 客户端与超时 helper。
// 只依赖标准库，不涉及协议编解码。
package httpx

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// ParseEndpoints 解析逗号分隔的端点列表：补默认 scheme、去掉尾部斜杠与 query/fragment。
func ParseEndpoints(raw string, tlsOn bool) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "://") {
			if tlsOn {
				part = "https://" + part
			} else {
				part = "http://" + part
			}
		}
		u, err := url.Parse(part)
		if err != nil || u.Host == "" {
			continue
		}
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawQuery = ""
		u.Fragment = ""
		out = append(out, strings.TrimRight(u.String(), "/"))
	}
	return out
}

// NewHTTPClient 基于默认 Transport 克隆一份客户端，按需启用 TLS、自定义 CA 与跳过校验。
func NewHTTPClient(tlsOn bool, caPath string, insecure bool) (*http.Client, error) {
	tr, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		tr = &http.Transport{}
	}
	clone := tr.Clone()
	cfg := &tls.Config{InsecureSkipVerify: insecure} // #nosec G402 -- explicit user option
	if caPath != "" {
		pem, err := os.ReadFile(caPath)
		if err != nil {
			return nil, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("invalid CA certificate %s", caPath)
		}
		cfg.RootCAs = pool
	}
	if tlsOn || caPath != "" || insecure {
		clone.TLSClientConfig = cfg
	}
	return &http.Client{Transport: clone}, nil
}

// WithTimeout 只在调用方没有更早 deadline 时加超时；d<=0 只派生可取消上下文。
func WithTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return context.WithCancel(ctx)
	}
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}
