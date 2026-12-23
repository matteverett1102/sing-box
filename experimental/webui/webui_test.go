package webui

import (
	"bytes"
	"context"
	"encoding/base64"
	stdjson "encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/sagernet/sing-box/experimental/deprecated"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing/service"
)

func testBaseContext() context.Context {
	return include.Context(service.ContextWith(context.Background(), deprecated.NewStderrManager(log.StdLogger())))
}

func writeMinimalConfig(t *testing.T, dir string) string {
	t.Helper()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := `{
  "log": { "level": "error" },
  "outbounds": [
    {
      "type": "selector",
      "tag": "proxy",
      "outbounds": ["direct", "socks-a"],
      "default": "direct"
    },
    {
      "type": "socks",
      "tag": "socks-a",
      "server": "127.0.0.1",
      "server_port": 10808
    },
    {
      "type": "direct",
      "tag": "direct"
    }
  ],
  "route": {
    "final": "proxy"
  },
  "experimental": {
    "cache_file": {
      "enabled": true,
      "path": "` + filepath.Join(dir, "cache.db") + `"
    }
  }
}`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return cfgPath
}

func TestParseLinks(t *testing.T) {
	vmessJSON := `{"v":"2","ps":"VMess-JP","add":"jp.example.com","port":"443","id":"11111111-1111-1111-1111-111111111111","aid":"0","scy":"auto","net":"ws","type":"none","host":"jp.example.com","path":"/ws","tls":"tls"}`
	vmessURI := "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessJSON))
	ssCreds := base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:secretpass"))
	ssURI := "ss://" + ssCreds + "@ss.example.com:8388#SS-Node"

	input := "\n" +
		"vless://22222222-2222-2222-2222-222222222222@vless.example.com:443?security=reality&sni=www.microsoft.com&fp=chrome&pbk=pubkey123&sid=abcd&flow=xtls-rprx-vision#VLESS-Reality\n" +
		vmessURI + "\n" +
		"trojan://mypass@trojan.example.com:443?sni=trojan.example.com#Trojan-US\n" +
		ssURI + "\n" +
		"hysteria2://hy2pass@hy2.example.com:443?sni=hy2.example.com&insecure=1#HY2-SG\n" +
		"tuic://33333333-3333-3333-3333-333333333333:tuicpass@tuic.example.com:443?alpn=h3&congestion_control=bbr#TUIC-HK\n" +
		"socks5://user:pass@127.0.0.1:1080#Local-SOCKS\n"

	nodes, warnings := ParseLinks(input)
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if len(nodes) != 7 {
		t.Fatalf("expected 7 parsed nodes, got %d", len(nodes))
	}

	// Verify VLESS Reality fields
	if nodes[0]["type"] != "vless" || nodes[0]["tag"] != "VLESS-Reality" || nodes[0]["flow"] != "xtls-rprx-vision" {
		t.Fatalf("unexpected vless node: %+v", nodes[0])
	}
	// Verify Shadowsocks
	if nodes[3]["type"] != "shadowsocks" || nodes[3]["method"] != "aes-256-gcm" || nodes[3]["password"] != "secretpass" {
		t.Fatalf("unexpected ss node: %+v", nodes[3])
	}
	// Verify base64 subscription decoding
	b64Sub := base64.StdEncoding.EncodeToString([]byte(input))
	b64Nodes, _ := ParseLinks(b64Sub)
	if len(b64Nodes) != 7 {
		t.Fatalf("expected 7 nodes from base64 subscription, got %d", len(b64Nodes))
	}
}

func TestServerEndToEndLifecycle(t *testing.T) {
	dir := t.TempDir()
	cfgPath := writeMinimalConfig(t, dir)

	srv := NewServer(Options{
		Context:    testBaseContext(),
		ConfigPath: cfgPath,
		Secret:     "test-secret",
	})
	if err := srv.StartCore(); err != nil {
		t.Fatalf("StartCore failed: %v", err)
	}
	defer srv.StopCore()

	handler := srv.Handler()

	// 1. Unauthorized request without secret should return 401.
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without secret, got %d", rec.Code)
	}

	doJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = stdjson.NewEncoder(&buf).Encode(body)
		}
		r := httptest.NewRequest(method, path, &buf)
		r.Header.Set("Authorization", "Bearer test-secret")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	// 2. Check status (core running).
	w := doJSON(http.MethodGet, "/api/status", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status failed: %d %s", w.Code, w.Body.String())
	}

	// 3. Add a new HTTP proxy node.
	w = doJSON(http.MethodPost, "/api/nodes", map[string]any{
		"node": map[string]any{
			"type":        "http",
			"tag":         "http-test",
			"server":      "127.0.0.1",
			"server_port": 18080,
		},
		"add_to_selector": true,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("add node failed: %d %s", w.Code, w.Body.String())
	}

	// 4. Reject invalid protocol/config without corrupting config.json.
	w = doJSON(http.MethodPost, "/api/nodes", map[string]any{
		"node": map[string]any{
			"type": "nonexistent-proto",
			"tag":  "bad-node",
		},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid protocol, got %d", w.Code)
	}

	// 5. Switch active node live to "http-test".
	w = doJSON(http.MethodPost, "/api/switch", map[string]any{
		"selector": "proxy",
		"tag":      "http-test",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("switch failed: %d %s", w.Code, w.Body.String())
	}
	var swResp map[string]any
	_ = stdjson.Unmarshal(w.Body.Bytes(), &swResp)
	if swResp["switched_live"] != true || swResp["selected"] != "http-test" {
		t.Fatalf("expected live switch to http-test, got %+v", swResp)
	}

	// 6. Verify persisted selection via GET /api/nodes.
	w = doJSON(http.MethodGet, "/api/nodes", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list nodes failed: %d", w.Code)
	}
	var listResp struct {
		Selectors []SelectorInfo `json:"selectors"`
	}
	_ = stdjson.Unmarshal(w.Body.Bytes(), &listResp)
	if len(listResp.Selectors) != 1 || listResp.Selectors[0].Current != "http-test" {
		t.Fatalf("expected selector current=http-test, got %+v", listResp.Selectors)
	}

	// 7. Import links and save.
	w = doJSON(http.MethodPost, "/api/import/links", map[string]any{
		"input": "socks5://127.0.0.1:10809#Imported-Socks",
		"save":  true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("import links failed: %d %s", w.Code, w.Body.String())
	}

	// 8. Delete the imported node.
	w = doJSON(http.MethodDelete, "/api/nodes/Imported-Socks", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("delete node failed: %d %s", w.Code, w.Body.String())
	}

	// 9. Serve embedded index.html at /.
	idxReq := httptest.NewRequest(http.MethodGet, "/", nil)
	idxRec := httptest.NewRecorder()
	handler.ServeHTTP(idxRec, idxReq)
	if idxRec.Code != http.StatusOK || !bytes.Contains(idxRec.Body.Bytes(), []byte("sing-box Gateway")) {
		t.Fatalf("expected embedded index.html, got %d", idxRec.Code)
	}
}
