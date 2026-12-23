package webui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	C "github.com/sagernet/sing-box/constant"
)

// ParseLinks parses one or more proxy share links (raw lines or base64-encoded subscription body)
// into sing-box outbound JSON maps.
func ParseLinks(input string) ([]map[string]any, []string) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return nil, []string{"empty input"}
	}

	// If input doesn't contain "://", try decoding as base64 subscription payload.
	if !strings.Contains(trimmed, "://") {
		if decoded, err := decodeBase64Flexible(trimmed); err == nil && strings.Contains(decoded, "://") {
			trimmed = decoded
		}
	}

	lines := strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n")
	var (
		nodes    []map[string]any
		warnings []string
		usedTags = make(map[string]int)
	)

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		node, err := ParseSingleLink(line)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", truncate(line, 48), err))
			continue
		}
		tag, _ := node["tag"].(string)
		if tag == "" {
			tag = fmt.Sprintf("%s-%d", node["type"], len(nodes)+1)
		}
		if count, exists := usedTags[tag]; exists {
			usedTags[tag] = count + 1
			tag = fmt.Sprintf("%s-%d", tag, count+1)
		} else {
			usedTags[tag] = 1
		}
		node["tag"] = tag
		nodes = append(nodes, node)
	}
	return nodes, warnings
}

// FetchSubscription downloads a subscription URL and parses its nodes.
func FetchSubscription(ctx context.Context, subURL string) ([]map[string]any, []string, error) {
	parsedURL, err := url.Parse(strings.TrimSpace(subURL))
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return nil, nil, fmt.Errorf("invalid subscription URL")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "sing-box-webui/1.0")

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch subscription: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("subscription HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20)) // 4 MiB limit
	if err != nil {
		return nil, nil, fmt.Errorf("read subscription: %w", err)
	}

	// If the subscription returns a full sing-box JSON config or JSON array of outbounds, handle that too.
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "{") {
		var rawCfg map[string]any
		if json.Unmarshal(body, &rawCfg) == nil {
			if outbounds, ok := rawCfg["outbounds"].([]any); ok {
				var nodes []map[string]any
				for _, item := range outbounds {
					if m, ok := item.(map[string]any); ok {
						t, _ := m["type"].(string)
						if t != "" && t != C.TypeDirect && t != C.TypeBlock && t != C.TypeSelector && t != C.TypeURLTest && t != C.TypeDNS {
							nodes = append(nodes, m)
						}
					}
				}
				if len(nodes) > 0 {
					return nodes, nil, nil
				}
			}
		}
	}

	nodes, warnings := ParseLinks(trimmed)
	if len(nodes) == 0 {
		return nil, warnings, fmt.Errorf("no valid proxy nodes found in subscription")
	}
	return nodes, warnings, nil
}

// ParseSingleLink parses a single share URI into a sing-box outbound map.
func ParseSingleLink(raw string) (map[string]any, error) {
	raw = strings.TrimSpace(raw)
	idx := strings.Index(raw, "://")
	if idx <= 0 {
		return nil, fmt.Errorf("missing URI scheme")
	}
	scheme := strings.ToLower(raw[:idx])
	switch scheme {
	case "vless":
		return parseVLESS(raw)
	case "vmess":
		return parseVMess(raw)
	case "trojan":
		return parseTrojan(raw)
	case "ss":
		return parseShadowsocks(raw)
	case "hysteria2", "hy2":
		return parseHysteria2(raw)
	case "tuic":
		return parseTUIC(raw)
	case "anytls":
		return parseAnyTLS(raw)
	case "socks", "socks5", "socks4", "socks4a":
		return parseSOCKS(raw, scheme)
	case "http", "https":
		return parseHTTP(raw, scheme)
	default:
		return nil, fmt.Errorf("unsupported URI scheme %q (use Raw JSON tab for any sing-box protocol)", scheme)
	}
}

func parseVLESS(raw string) (map[string]any, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	uuid := u.User.Username()
	host := u.Hostname()
	port, err := parsePort(u.Port(), 443)
	if err != nil || host == "" || uuid == "" {
		return nil, fmt.Errorf("invalid vless URI: missing uuid, host, or port")
	}

	q := u.Query()
	tag := decodeFragment(u.Fragment, fmt.Sprintf("vless-%s", host))

	node := map[string]any{
		"type":        C.TypeVLESS,
		"tag":         tag,
		"server":      host,
		"server_port": port,
		"uuid":        uuid,
	}

	if flow := q.Get("flow"); flow != "" {
		node["flow"] = flow
	}
	if packetEncoding := q.Get("packetEncoding"); packetEncoding != "" {
		node["packet_encoding"] = packetEncoding
	}

	security := strings.ToLower(q.Get("security"))
	if security == "tls" || security == "reality" {
		tlsCfg := map[string]any{
			"enabled": true,
		}
		if sni := firstNonEmpty(q.Get("sni"), q.Get("peer"), host); sni != "" {
			tlsCfg["server_name"] = sni
		}
		if q.Get("allowInsecure") == "1" || strings.EqualFold(q.Get("allowInsecure"), "true") || q.Get("insecure") == "1" {
			tlsCfg["insecure"] = true
		}
		if alpn := q.Get("alpn"); alpn != "" {
			tlsCfg["alpn"] = splitNonEmpty(alpn, ",")
		}
		if fp := q.Get("fp"); fp != "" {
			tlsCfg["utls"] = map[string]any{
				"enabled":     true,
				"fingerprint": fp,
			}
		}
		if security == "reality" {
			reality := map[string]any{
				"enabled":    true,
				"public_key": q.Get("pbk"),
			}
			if sid := q.Get("sid"); sid != "" {
				reality["short_id"] = sid
			}
			tlsCfg["reality"] = reality
			if _, hasUTLS := tlsCfg["utls"]; !hasUTLS {
				tlsCfg["utls"] = map[string]any{
					"enabled":     true,
					"fingerprint": "chrome",
				}
			}
		}
		node["tls"] = tlsCfg
	}

	if transport := buildTransportFromQuery(q); transport != nil {
		node["transport"] = transport
	}

	return node, nil
}

func parseVMess(raw string) (map[string]any, error) {
	payload := strings.TrimPrefix(raw, "vmess://")
	decoded, err := decodeBase64Flexible(payload)
	if err != nil {
		return nil, fmt.Errorf("invalid vmess base64: %w", err)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(decoded), &v); err != nil {
		return nil, fmt.Errorf("invalid vmess JSON: %w", err)
	}

	host := stringVal(v["add"])
	uuid := stringVal(v["id"])
	port := intVal(v["port"])
	if host == "" || uuid == "" || port <= 0 {
		return nil, fmt.Errorf("vmess missing host, port, or id")
	}
	tag := firstNonEmpty(stringVal(v["ps"]), fmt.Sprintf("vmess-%s", host))
	security := firstNonEmpty(stringVal(v["scy"]), "auto")
	alterID := intVal(v["aid"])

	node := map[string]any{
		"type":        C.TypeVMess,
		"tag":         tag,
		"server":      host,
		"server_port": port,
		"uuid":        uuid,
		"security":    security,
		"alter_id":    alterID,
	}

	if strings.EqualFold(stringVal(v["tls"]), "tls") {
		tlsCfg := map[string]any{
			"enabled":     true,
			"server_name": firstNonEmpty(stringVal(v["sni"]), stringVal(v["host"]), host),
		}
		if fp := stringVal(v["fp"]); fp != "" {
			tlsCfg["utls"] = map[string]any{
				"enabled":     true,
				"fingerprint": fp,
			}
		}
		if alpn := stringVal(v["alpn"]); alpn != "" {
			tlsCfg["alpn"] = splitNonEmpty(alpn, ",")
		}
		node["tls"] = tlsCfg
	}

	netType := strings.ToLower(stringVal(v["net"]))
	wsHost := stringVal(v["host"])
	wsPath := stringVal(v["path"])
	switch netType {
	case "ws":
		tr := map[string]any{"type": "ws"}
		if wsPath != "" {
			tr["path"] = wsPath
		}
		if wsHost != "" {
			tr["headers"] = map[string]any{"Host": wsHost}
		}
		node["transport"] = tr
	case "grpc":
		tr := map[string]any{"type": "grpc"}
		if wsPath != "" {
			tr["service_name"] = wsPath
		}
		node["transport"] = tr
	case "h2", "http":
		tr := map[string]any{"type": "http"}
		if wsPath != "" {
			tr["path"] = wsPath
		}
		if wsHost != "" {
			tr["host"] = splitNonEmpty(wsHost, ",")
		}
		node["transport"] = tr
	case "httpupgrade":
		tr := map[string]any{"type": "httpupgrade"}
		if wsPath != "" {
			tr["path"] = wsPath
		}
		if wsHost != "" {
			tr["host"] = wsHost
		}
		node["transport"] = tr
	}

	return node, nil
}

func parseTrojan(raw string) (map[string]any, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	password := u.User.Username()
	host := u.Hostname()
	port, err := parsePort(u.Port(), 443)
	if err != nil || host == "" || password == "" {
		return nil, fmt.Errorf("invalid trojan URI")
	}

	q := u.Query()
	tag := decodeFragment(u.Fragment, fmt.Sprintf("trojan-%s", host))

	tlsCfg := map[string]any{
		"enabled":     true,
		"server_name": firstNonEmpty(q.Get("sni"), q.Get("peer"), host),
	}
	if q.Get("allowInsecure") == "1" || strings.EqualFold(q.Get("allowInsecure"), "true") || q.Get("insecure") == "1" {
		tlsCfg["insecure"] = true
	}
	if alpn := q.Get("alpn"); alpn != "" {
		tlsCfg["alpn"] = splitNonEmpty(alpn, ",")
	}
	if fp := q.Get("fp"); fp != "" {
		tlsCfg["utls"] = map[string]any{
			"enabled":     true,
			"fingerprint": fp,
		}
	}

	node := map[string]any{
		"type":        C.TypeTrojan,
		"tag":         tag,
		"server":      host,
		"server_port": port,
		"password":    password,
		"tls":         tlsCfg,
	}

	if transport := buildTransportFromQuery(q); transport != nil {
		node["transport"] = transport
	}
	return node, nil
}

func parseShadowsocks(raw string) (map[string]any, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	tag := decodeFragment(u.Fragment, "")

	var method, password, host string
	var port int

	if u.Host != "" && u.User != nil {
		// SIP002 format: ss://base64(method:password)@host:port#tag OR ss://method:password@host:port#tag
		host = u.Hostname()
		port, err = parsePort(u.Port(), 0)
		if err != nil || port == 0 {
			return nil, fmt.Errorf("invalid shadowsocks port")
		}
		if pass, hasPass := u.User.Password(); hasPass {
			method = u.User.Username()
			password = pass
		} else {
			decoded, decErr := decodeBase64Flexible(u.User.Username())
			if decErr != nil {
				return nil, fmt.Errorf("invalid shadowsocks userinfo: %w", decErr)
			}
			parts := strings.SplitN(decoded, ":", 2)
			if len(parts) != 2 {
				return nil, fmt.Errorf("invalid shadowsocks credentials")
			}
			method, password = parts[0], parts[1]
		}
	} else {
		// Legacy format: ss://base64(method:password@host:port)#tag
		body := strings.TrimPrefix(raw, "ss://")
		if hashIdx := strings.Index(body, "#"); hashIdx >= 0 {
			tag = decodeFragment(body[hashIdx+1:], "")
			body = body[:hashIdx]
		}
		decoded, decErr := decodeBase64Flexible(body)
		if decErr != nil {
			return nil, fmt.Errorf("invalid legacy shadowsocks URI: %w", decErr)
		}
		atIdx := strings.LastIndex(decoded, "@")
		if atIdx < 0 {
			return nil, fmt.Errorf("invalid legacy shadowsocks format")
		}
		creds := strings.SplitN(decoded[:atIdx], ":", 2)
		if len(creds) != 2 {
			return nil, fmt.Errorf("invalid shadowsocks method:password")
		}
		method, password = creds[0], creds[1]
		hostPort, parseErr := url.Parse("ss://" + decoded[atIdx+1:])
		if parseErr != nil {
			return nil, parseErr
		}
		host = hostPort.Hostname()
		port, err = parsePort(hostPort.Port(), 0)
		if err != nil || port == 0 {
			return nil, fmt.Errorf("invalid shadowsocks port")
		}
	}

	if tag == "" {
		tag = fmt.Sprintf("ss-%s", host)
	}
	return map[string]any{
		"type":        C.TypeShadowsocks,
		"tag":         tag,
		"server":      host,
		"server_port": port,
		"method":      method,
		"password":    password,
	}, nil
}

func parseHysteria2(raw string) (map[string]any, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	port, err := parsePort(u.Port(), 443)
	if err != nil || host == "" {
		return nil, fmt.Errorf("invalid hysteria2 URI")
	}
	password := u.User.String()
	if unescaped, uErr := url.QueryUnescape(password); uErr == nil {
		password = unescaped
	}
	q := u.Query()
	tag := decodeFragment(u.Fragment, fmt.Sprintf("hy2-%s", host))

	tlsCfg := map[string]any{
		"enabled":     true,
		"server_name": firstNonEmpty(q.Get("sni"), host),
	}
	if q.Get("insecure") == "1" || strings.EqualFold(q.Get("insecure"), "true") {
		tlsCfg["insecure"] = true
	}

	node := map[string]any{
		"type":        C.TypeHysteria2,
		"tag":         tag,
		"server":      host,
		"server_port": port,
		"password":    password,
		"tls":         tlsCfg,
	}

	if obfs := q.Get("obfs"); obfs != "" && obfs != "none" {
		node["obfs"] = map[string]any{
			"type":     obfs,
			"password": q.Get("obfs-password"),
		}
	}
	return node, nil
}

func parseTUIC(raw string) (map[string]any, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	port, err := parsePort(u.Port(), 443)
	if err != nil || host == "" {
		return nil, fmt.Errorf("invalid tuic URI")
	}
	uuid := u.User.Username()
	password, _ := u.User.Password()
	q := u.Query()
	tag := decodeFragment(u.Fragment, fmt.Sprintf("tuic-%s", host))

	tlsCfg := map[string]any{
		"enabled":     true,
		"server_name": firstNonEmpty(q.Get("sni"), host),
	}
	if alpn := q.Get("alpn"); alpn != "" {
		tlsCfg["alpn"] = splitNonEmpty(alpn, ",")
	}
	if q.Get("allow_insecure") == "1" || q.Get("insecure") == "1" {
		tlsCfg["insecure"] = true
	}

	node := map[string]any{
		"type":        C.TypeTUIC,
		"tag":         tag,
		"server":      host,
		"server_port": port,
		"uuid":        uuid,
		"password":    password,
		"tls":         tlsCfg,
	}
	if cc := q.Get("congestion_control"); cc != "" {
		node["congestion_control"] = cc
	}
	if udpRelay := q.Get("udp_relay_mode"); udpRelay != "" {
		node["udp_relay_mode"] = udpRelay
	}
	return node, nil
}

func parseAnyTLS(raw string) (map[string]any, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	port, err := parsePort(u.Port(), 443)
	if err != nil || host == "" {
		return nil, fmt.Errorf("invalid anytls URI")
	}
	q := u.Query()
	tag := decodeFragment(u.Fragment, fmt.Sprintf("anytls-%s", host))

	tlsCfg := map[string]any{
		"enabled":     true,
		"server_name": firstNonEmpty(q.Get("sni"), host),
	}
	if q.Get("insecure") == "1" || strings.EqualFold(q.Get("insecure"), "true") {
		tlsCfg["insecure"] = true
	}
	return map[string]any{
		"type":        C.TypeAnyTLS,
		"tag":         tag,
		"server":      host,
		"server_port": port,
		"password":    u.User.Username(),
		"tls":         tlsCfg,
	}, nil
}

func parseSOCKS(raw string, scheme string) (map[string]any, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	port, err := parsePort(u.Port(), 1080)
	if err != nil || host == "" {
		return nil, fmt.Errorf("invalid socks URI")
	}
	tag := decodeFragment(u.Fragment, fmt.Sprintf("socks-%s", host))
	version := "5"
	if scheme == "socks4" {
		version = "4"
	} else if scheme == "socks4a" {
		version = "4a"
	}
	node := map[string]any{
		"type":        C.TypeSOCKS,
		"tag":         tag,
		"server":      host,
		"server_port": port,
		"version":     version,
	}
	if u.User != nil {
		if user := u.User.Username(); user != "" {
			node["username"] = user
		}
		if pass, ok := u.User.Password(); ok {
			node["password"] = pass
		}
	}
	return node, nil
}

func parseHTTP(raw string, scheme string) (map[string]any, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	defaultPort := 80
	if scheme == "https" {
		defaultPort = 443
	}
	port, err := parsePort(u.Port(), defaultPort)
	if err != nil || host == "" {
		return nil, fmt.Errorf("invalid http URI")
	}
	tag := decodeFragment(u.Fragment, fmt.Sprintf("http-%s", host))
	node := map[string]any{
		"type":        C.TypeHTTP,
		"tag":         tag,
		"server":      host,
		"server_port": port,
	}
	if u.User != nil {
		if user := u.User.Username(); user != "" {
			node["username"] = user
		}
		if pass, ok := u.User.Password(); ok {
			node["password"] = pass
		}
	}
	if scheme == "https" {
		node["tls"] = map[string]any{
			"enabled":     true,
			"server_name": host,
		}
	}
	return node, nil
}

func buildTransportFromQuery(q url.Values) map[string]any {
	t := strings.ToLower(q.Get("type"))
	switch t {
	case "ws":
		tr := map[string]any{"type": "ws"}
		if path := q.Get("path"); path != "" {
			tr["path"] = path
		}
		if host := q.Get("host"); host != "" {
			tr["headers"] = map[string]any{"Host": host}
		}
		return tr
	case "grpc":
		tr := map[string]any{"type": "grpc"}
		if sn := firstNonEmpty(q.Get("serviceName"), q.Get("path")); sn != "" {
			tr["service_name"] = sn
		}
		return tr
	case "http", "h2":
		tr := map[string]any{"type": "http"}
		if path := q.Get("path"); path != "" {
			tr["path"] = path
		}
		if host := q.Get("host"); host != "" {
			tr["host"] = splitNonEmpty(host, ",")
		}
		return tr
	case "httpupgrade":
		tr := map[string]any{"type": "httpupgrade"}
		if path := q.Get("path"); path != "" {
			tr["path"] = path
		}
		if host := q.Get("host"); host != "" {
			tr["host"] = host
		}
		return tr
	default:
		return nil
	}
}

func decodeBase64Flexible(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		if b, err := enc.DecodeString(s); err == nil {
			return string(b), nil
		}
	}
	return "", fmt.Errorf("invalid base64 encoding")
}

func parsePort(portStr string, fallback int) (int, error) {
	if portStr == "" {
		return fallback, nil
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p < 1 || p > 65535 {
		return 0, fmt.Errorf("invalid port %q", portStr)
	}
	return p, nil
}

func decodeFragment(fragment string, fallback string) string {
	if fragment == "" {
		return fallback
	}
	if unescaped, err := url.QueryUnescape(fragment); err == nil && strings.TrimSpace(unescaped) != "" {
		return strings.TrimSpace(unescaped)
	}
	return strings.TrimSpace(fragment)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func splitNonEmpty(s string, sep string) []string {
	var out []string
	for _, part := range strings.Split(s, sep) {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func stringVal(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatInt(int64(x), 10)
	default:
		return ""
	}
}

func intVal(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
