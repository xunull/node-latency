// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0

// Package clashapi reads which proxy node Clash Verge Rev is currently using,
// via the mihomo RESTful API it embeds.
//
//	import "github.com/xunull/node-latency/clashapi"
//
//	c, _ := clashapi.NewClient(clashapi.Options{})
//	res, _ := c.CurrentNode(ctx, "GLOBAL") // res.Node, res.Source
//
// Connection probe (D2): prefer the unix socket Clash Verge exposes on
// macOS/Linux (no secret needed), fall back to the TCP external-controller
// (needs the "External Controller" switch enabled + a secret).
//
//	socket: /tmp/verge/verge-mihomo.sock   (env CLASH_SOCK)
//	tcp:    http://127.0.0.1:9090          (env CLASH_API, secret via CLASH_SECRET)
//
// The socket path is an undocumented Clash Verge implementation detail and may
// drift across versions; that is why TCP is kept as a fallback.
//
// Licensing: this package transitively pulls in mihomo, so it inherits GPL-3.0;
// any project importing it must be GPL-3.0 compatible.
package clashapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	// DefaultSocketPath is where Clash Verge Rev exposes the mihomo API on
	// macOS/Linux. Accessing it does not require the secret.
	DefaultSocketPath = "/tmp/verge/verge-mihomo.sock"
	// DefaultAPIURL is the TCP external-controller fallback.
	DefaultAPIURL = "http://127.0.0.1:9090"

	defaultTimeout = 5 * time.Second
)

// Options configures a Client. Every field is optional; the zero value probes
// the default socket then the default TCP address. Env vars CLASH_SOCK /
// CLASH_API / CLASH_SECRET override the defaults (explicit Options fields win
// over env, which win over the built-in defaults).
type Options struct {
	SocketPath string
	APIURL     string
	Secret     string
	Timeout    time.Duration
}

// Client is a thin mihomo API reader. Construct with NewClient.
type Client struct {
	httpClient *http.Client
	baseURL    string
	secret     string
	via        string // "socket" | "tcp", used in error messages
	sockPath   string
	apiURL     string
}

// NewClient selects the transport: the unix socket if it exists, otherwise the
// TCP external-controller. It does not dial yet; connection errors surface on
// the first request (CurrentNode) with an actionable message.
func NewClient(opts Options) (*Client, error) {
	sockPath := firstNonEmpty(opts.SocketPath, os.Getenv("CLASH_SOCK"), DefaultSocketPath)
	apiURL := firstNonEmpty(opts.APIURL, os.Getenv("CLASH_API"), DefaultAPIURL)
	secret := firstNonEmpty(opts.Secret, os.Getenv("CLASH_SECRET"))
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	c := &Client{secret: secret, sockPath: sockPath, apiURL: apiURL}
	if fi, err := os.Stat(sockPath); err == nil && fi.Mode()&os.ModeSocket != 0 {
		c.httpClient = &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					var d net.Dialer
					return d.DialContext(ctx, "unix", sockPath)
				},
			},
		}
		c.baseURL = "http://localhost"
		c.via = "socket"
	} else {
		c.httpClient = &http.Client{Timeout: timeout}
		c.baseURL = strings.TrimRight(apiURL, "/")
		c.via = "tcp"
	}
	return c, nil
}

// doGET fetches path and decodes the JSON body into out. Dial failures and
// auth failures are wrapped with human-readable, actionable hints.
func (c *Client) doGET(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	if c.via == "tcp" && c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接 Clash Verge API (via %s: socket=%s api=%s): %w; "+
			"TCP 方式需在 GUI 开启 External Controller", c.via, c.sockPath, c.apiURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("Clash Verge API 鉴权失败 (401): secret 不正确或缺失 " +
			"(用 -clash-secret 或 CLASH_SECRET 提供)")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Clash Verge API 返回 HTTP %d (%s)", resp.StatusCode, path)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
