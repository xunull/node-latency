// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Source loaders: read proxies from one of
//   - HTTP(S) subscription URL   (most common: a "机场" link returning base64 URI list)
//   - Local YAML file             (mihomo's `proxies:` format)
//   - Local JSON file             (mihomo's JSON config proxies)
//
// Auto-detection: subscription URLs whose body parses as one URI per line
// (regardless of base64 wrapping) are routed through internal/convert.
// YAML/JSON files are routed through adapter.ParseProxy with the appropriate
// decoder tag.

package source

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xunull/node-latency/internal/convert"

	"github.com/metacubex/mihomo/adapter"
	"gopkg.in/yaml.v3"
)

// DefaultHTTPTimeout is the timeout for fetching a subscription URL.
const DefaultHTTPTimeout = 20 * time.Second

// MaxBodyBytes caps a subscription response at 32 MiB to avoid OOM on hostile servers.
const MaxBodyBytes = 32 * 1024 * 1024

// HTTPClient is the http.Client used for subscription fetches. Tests can override.
var HTTPClient = &http.Client{Timeout: DefaultHTTPTimeout}

// LoadHTTP fetches a subscription URL and returns the raw bytes.
// The caller decides how to interpret the bytes (base64 vs YAML vs JSON).
func LoadHTTP(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "clash.meta/node-latency")
	resp, err := HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("subscription fetch failed: HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, MaxBodyBytes))
}

// LoadFile reads a local file by path.
func LoadFile(path string) ([]byte, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, MaxBodyBytes))
}

// ParsedProxies is the in-memory form after the loader decides how to decode
// the raw bytes. It mirrors mihomo's adapter.ParseProxy input shape.
type ParsedProxies struct {
	Proxies []map[string]any
}

// FromSubscriptionBytes decodes subscription bytes (URI list, possibly base64).
// Uses mihomo's internal/convert package (vendored locally).
func FromSubscriptionBytes(buf []byte) ([]map[string]any, error) {
	return convert.ConvertsV2Ray(buf)
}

// FromYAMLBytes decodes a mihomo-style YAML config and extracts the proxies list.
// Accepts either:
//   - a top-level `proxies:` list, or
//   - the file is just a YAML list of proxy maps.
func FromYAMLBytes(buf []byte) ([]map[string]any, error) {
	// Try top-level "proxies" key first.
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(buf, &doc); err == nil && len(doc.Proxies) > 0 {
		return doc.Proxies, nil
	}
	// Fallback: whole file is a list.
	var list []map[string]any
	if err := yaml.Unmarshal(buf, &list); err == nil && len(list) > 0 {
		return list, nil
	}
	return nil, fmt.Errorf("yaml: no proxies found")
}

// FromJSONBytes decodes a mihomo-style JSON config and extracts the proxies list.
func FromJSONBytes(buf []byte) ([]map[string]any, error) {
	var doc struct {
		Proxies []map[string]any `json:"proxies"`
	}
	if err := json.Unmarshal(buf, &doc); err == nil && len(doc.Proxies) > 0 {
		return doc.Proxies, nil
	}
	var list []map[string]any
	if err := json.Unmarshal(buf, &list); err == nil && len(list) > 0 {
		return list, nil
	}
	return nil, fmt.Errorf("json: no proxies found")
}

// SniffFormat peeks at the first non-whitespace byte to decide which decoder to use.
func SniffFormat(buf []byte) string {
	trimmed := strings.TrimLeft(string(buf), " \t\r\n")
	if trimmed == "" {
		return "empty"
	}
	switch trimmed[0] {
	case '{', '[':
		return "json"
	case 's', 'v', 't', 'h', 'S', 'V', 'T', 'H':
		// URI scheme: ss://, vmess://, vless://, trojan://, hysteria://, hysteria2://, socks5://, http(s)://
		return "subscription"
	default:
		// YAML or base64-wrapped subscription
		if isLikelyBase64(trimmed) {
			return "subscription-base64"
		}
		return "yaml"
	}
}

func isLikelyBase64(s string) bool {
	for i, c := range s {
		if i >= 64 {
			break
		}
		switch {
		case c >= 'A' && c <= 'Z':
		case c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9':
		case c == '+' || c == '/' || c == '=' || c == '-' || c == '_':
		case c == '\n' || c == '\r':
		default:
			return false
		}
	}
	return true
}

// ParseUniversal dispatches to the right decoder based on sniffed format.
// "auto" mode tries subscription first (since most "机场" links are that),
// then falls back to YAML/JSON.
func ParseUniversal(buf []byte) ([]map[string]any, string, error) {
	fmtType := SniffFormat(buf)
	switch fmtType {
	case "subscription", "subscription-base64":
		proxies, err := FromSubscriptionBytes(buf)
		if err == nil {
			return proxies, "subscription", nil
		}
		// Fallback: maybe it's YAML/JSON after all.
		if p, err2 := FromYAMLBytes(buf); err2 == nil {
			return p, "yaml", nil
		}
		if p, err2 := FromJSONBytes(buf); err2 == nil {
			return p, "json", nil
		}
		return nil, "subscription", err
	case "json":
		proxies, err := FromJSONBytes(buf)
		if err == nil {
			return proxies, "json", nil
		}
		// Maybe it was subscription wrapped in JSON.
		if p, err2 := FromSubscriptionBytes(buf); err2 == nil {
			return p, "subscription", nil
		}
		return nil, "json", err
	default:
		proxies, err := FromYAMLBytes(buf)
		if err == nil {
			return proxies, "yaml", nil
		}
		if p, err2 := FromJSONBytes(buf); err2 == nil {
			return p, "json", nil
		}
		return nil, "yaml", err
	}
}

// BuildProxies runs adapter.ParseProxy on each mapping. The resulting C.Proxy
// objects are what the latency runner dials through.
func BuildProxies(mappings []map[string]any) ([]any, error) {
	out := make([]any, 0, len(mappings))
	for i, m := range mappings {
		p, err := adapter.ParseProxy(m)
		if err != nil {
			return nil, fmt.Errorf("proxy %d: %w", i, err)
		}
		out = append(out, p)
	}
	return out, nil
}
