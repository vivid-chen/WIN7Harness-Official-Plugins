package core

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// NetworkHTTPClient 返回与用户“网络与更新”设置一致的 HTTP 客户端。
// 更新检查、更新下载、自检 TLS 探测都用它，避免模型能走代理而更新不能。
func NetworkHTTPClient(timeout time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy:           networkProxyFunc(Get()),
		TLSClientConfig: NetworkTLSConfig(""),
	}
	return &http.Client{Timeout: timeout, Transport: tr}
}

// NetworkTLSConfig 构造带用户 TLS 设置的配置：跳过校验（排障用）与补充根证书。
// serverName 为空时由 http.Transport 按目标主机填充。
func NetworkTLSConfig(serverName string) *tls.Config {
	cfg := &tls.Config{ServerName: serverName}
	c := Get()
	if c == nil {
		return cfg
	}
	cfg.InsecureSkipVerify = c.TLSInsecure
	extra := strings.TrimSpace(c.TLSExtraCA)
	if extra == "" {
		return cfg
	}
	data, err := os.ReadFile(extra)
	if err != nil {
		Logf("network: 读取补充根证书失败（%v），继续使用系统根证书", err)
		return cfg
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(data) {
		Logf("network: 补充根证书没有可用 PEM：%s", extra)
		return cfg
	}
	cfg.RootCAs = pool
	return cfg
}

// networkProxyFunc 把 ProxyMode 转成 Transport 的 Proxy 回调。
// system 用环境变量代理；manual 用配置的 ProxyURL；direct 明确不走代理。
func networkProxyFunc(c *Config) func(*http.Request) (*url.URL, error) {
	if c == nil {
		return http.ProxyFromEnvironment
	}
	switch strings.ToLower(strings.TrimSpace(c.ProxyMode)) {
	case "direct":
		return func(*http.Request) (*url.URL, error) { return nil, nil }
	case "manual":
		raw := strings.TrimSpace(c.ProxyURL)
		if raw == "" {
			return http.ProxyFromEnvironment
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			Logf("network: 手动代理地址不合法（%q），回退到环境变量代理", raw)
			return http.ProxyFromEnvironment
		}
		return http.ProxyURL(u)
	default:
		return http.ProxyFromEnvironment
	}
}
