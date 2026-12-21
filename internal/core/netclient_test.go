package core

import (
	"net/http"
	"testing"
)

func TestNetworkProxyFuncManualAndDirect(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.com/", nil)

	u, err := networkProxyFunc(&Config{ProxyMode: "manual", ProxyURL: "http://127.0.0.1:7890"})(req)
	if err != nil {
		t.Fatal(err)
	}
	if u == nil || u.Host != "127.0.0.1:7890" {
		t.Fatalf("手动代理未生效：%+v", u)
	}

	u, err = networkProxyFunc(&Config{ProxyMode: "direct"})(req)
	if err != nil {
		t.Fatal(err)
	}
	if u != nil {
		t.Fatalf("direct 模式不应返回代理：%+v", u)
	}
}
