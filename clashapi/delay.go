// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Delay actively probes a single proxy's latency through the mihomo RESTful API
// (GET /proxies/{name}/delay), reusing the same socket/TCP transport NewClient
// selected. CurrentNodeDelay composes CurrentNode + Delay so callers can get
// "the latency of the node Clash Verge is using right now" in one call.

package clashapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// DefaultTestURL is the latency probe target when none is given. It returns 204
// with an empty body, so it measures pure round-trip latency without download.
const DefaultTestURL = "https://www.gstatic.com/generate_204"

// NodeDelay pairs the currently-used node with a freshly measured latency.
type NodeDelay struct {
	Result       // Node / Source / Group, as resolved by CurrentNode
	DelayMS int  // measured round-trip latency in ms (0 when !Alive)
	Alive   bool // false when the proxy failed the probe (timeout / unreachable)
}

// delayResp is the success body of GET /proxies/{name}/delay.
type delayResp struct {
	Delay int `json:"delay"`
}

// Delay probes one proxy's latency via GET /proxies/{name}/delay.
//
// A proxy that FAILS the probe (timeout / unreachable) is a valid answer, not a
// client error: it returns (0, false, nil). Only controller/transport/auth/
// name problems return a non-nil error. testURL defaults to DefaultTestURL and
// timeout to the package default when their zero values are passed.
//
// NOTE: the probe runs inside the Client's own http timeout (Options.Timeout).
// Construct the Client with a timeout comfortably larger than this probe
// timeout, or the HTTP call is cut off before mihomo finishes the test.
func (c *Client) Delay(ctx context.Context, name, testURL string, timeout time.Duration) (int, bool, error) {
	if testURL == "" {
		testURL = DefaultTestURL
	}
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	q := url.Values{}
	q.Set("url", testURL)
	q.Set("timeout", strconv.FormatInt(timeout.Milliseconds(), 10))
	path := "/proxies/" + url.PathEscape(name) + "/delay?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return 0, false, err
	}
	if c.via == "tcp" && c.secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.secret)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, false, fmt.Errorf("无法连接 Clash Verge API (via %s: socket=%s api=%s): %w; "+
			"TCP 方式需在 GUI 开启 External Controller", c.via, c.sockPath, c.apiURL, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
		var dr delayResp
		if err := json.NewDecoder(resp.Body).Decode(&dr); err != nil {
			return 0, false, err
		}
		return dr.Delay, true, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return 0, false, fmt.Errorf("Clash Verge API 鉴权失败 (401): secret 不正确或缺失 " +
			"(用 -clash-secret 或 CLASH_SECRET 提供)")
	case resp.StatusCode == http.StatusNotFound:
		return 0, false, fmt.Errorf("节点 %q 不存在", name)
	default:
		// mihomo answers 408/5xx + {"message":...} when the proxy itself fails
		// the delay test. That is "the node is down", a legitimate result.
		return 0, false, nil
	}
}

// CurrentNodeDelay resolves the node Clash Verge is currently using (see
// CurrentNode) and probes its latency in one call. On a probe failure the
// returned NodeDelay still carries the node identity with Alive=false.
func (c *Client) CurrentNodeDelay(ctx context.Context, group, testURL string, timeout time.Duration) (NodeDelay, error) {
	res, err := c.CurrentNode(ctx, group)
	if err != nil {
		return NodeDelay{}, err
	}

	delay, alive, err := c.Delay(ctx, res.Node, testURL, timeout)
	if err != nil {
		return NodeDelay{Result: res}, err
	}
	return NodeDelay{Result: res, DelayMS: delay, Alive: alive}, nil
}
