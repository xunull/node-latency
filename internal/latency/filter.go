// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Pre-filter for proxies before they hit the concurrent runner. Two layers:
//   - Name regex (include + exclude)
//   - Type allowlist (e.g. "vmess,trojan" keeps only those two)

package latency

import (
	"regexp"
	"strings"

	C "github.com/metacubex/mihomo/constant"
)

// Filter holds optional include/exclude name patterns and an optional type allowlist.
// All empty fields mean "no constraint" (i.e. keep everything).
type Filter struct {
	Include *regexp.Regexp // nil = no include constraint
	Exclude *regexp.Regexp // nil = no exclude constraint
	Types   map[string]struct{}
}

// typeAliases maps user-friendly short names to mihomo's TitleCase type names.
// Empty value means "any of the aliases that share the canonical name will be
// normalized to the canonical one". This keeps the CLI ergonomic
// (`-type ss` works the same as `-type shadowsocks`).
var typeAliases = map[string]string{
	"ss":             "shadowsocks",
	"ssr":            "shadowsocksr",
	"shadowsocks":    "shadowsocks",
	"shadowsocksr":   "shadowsocksr",
	"vmess":          "vmess",
	"vless":          "vless",
	"trojan":         "trojan",
	"hysteria":       "hysteria",
	"hy":             "hysteria",
	"hy2":            "hysteria2",
	"hysteria2":      "hysteria2",
	"socks5":         "socks5",
	"socks":          "socks5",
	"http":           "http",
	"https":          "http",
	"snell":          "snell",
	"wireguard":      "wireguard",
	"wg":             "wireguard",
	"tuic":           "tuic",
	"mieru":          "mieru",
	"anytls":         "anytls",
	"ssh":            "ssh",
	"openvpn":        "openvpn",
	"tailscale":      "tailscale",
	"trusttunnel":    "trusttunnel",
	"sudoku":         "sudoku",
	"masque":         "masque",
	"gost-relay":     "gostrelay",
	"gostrelay":      "gostrelay",
}

// CompileFilter builds a Filter from raw string inputs. An empty string means
// "no constraint". An invalid regex returns an error.
func CompileFilter(include, exclude, typesCSV string) (Filter, error) {
	f := Filter{}
	if include != "" {
		re, err := regexp.Compile(include)
		if err != nil {
			return f, err
		}
		f.Include = re
	}
	if exclude != "" {
		re, err := regexp.Compile(exclude)
		if err != nil {
			return f, err
		}
		f.Exclude = re
	}
	if typesCSV != "" {
		f.Types = make(map[string]struct{})
		for _, t := range strings.Split(typesCSV, ",") {
			t = strings.TrimSpace(strings.ToLower(t))
			if t == "" {
				continue
			}
			if canonical, ok := typeAliases[t]; ok {
				f.Types[canonical] = struct{}{}
			} else {
				f.Types[t] = struct{}{}
			}
		}
	}
	return f, nil
}

// Apply returns the subset of proxies that pass the filter.
func (f Filter) Apply(proxies []C.Proxy) []C.Proxy {
	if f.Include == nil && f.Exclude == nil && len(f.Types) == 0 {
		return proxies
	}
	out := make([]C.Proxy, 0, len(proxies))
	for _, p := range proxies {
		if f.Include != nil && !f.Include.MatchString(p.Name()) {
			continue
		}
		if f.Exclude != nil && f.Exclude.MatchString(p.Name()) {
			continue
		}
		if len(f.Types) > 0 {
			t := strings.ToLower(p.Type().String())
			// Normalize mihomo "ShadowsocksR" → "shadowsocksr" (mihomo keeps the R in the same case)
			if t == "shadowsocksr" {
				t = "shadowsocksr"
			}
			if _, ok := f.Types[t]; !ok {
				continue
			}
		}
		out = append(out, p)
	}
	return out
}
