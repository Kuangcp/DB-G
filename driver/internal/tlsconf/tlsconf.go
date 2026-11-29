// Package tlsconf 按连接档案里的 CA 路径 / 跳过校验选项构造 *tls.Config，
// 供 MySQL / PostgreSQL / ClickHouse / rqlite 共用。
package tlsconf

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
)

// Config 返回传输层配置：caPath 为空时用系统根证书；非空时只信任该 PEM 里的证书。
// insecure 为 true 时跳过证书链与主机名校验（仅自签调试）。
func Config(caPath string, insecure bool) (*tls.Config, error) {
	cfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: insecure,
	}
	if caPath == "" {
		return cfg, nil
	}
	pem, err := os.ReadFile(caPath)
	if err != nil {
		return nil, fmt.Errorf("tls: read CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("tls: CA file contains no valid PEM certificate")
	}
	cfg.RootCAs = pool
	return cfg, nil
}

// ConfigForHost 在 Config 的基础上填好证书校验用的主机名（ClickHouse 自己
// 不会从地址里推导 ServerName）。
func ConfigForHost(caPath string, insecure bool, host string) (*tls.Config, error) {
	cfg, err := Config(caPath, insecure)
	if err != nil {
		return nil, err
	}
	if host != "" {
		cfg.ServerName = host
	}
	return cfg, nil
}
