// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Tests for the config-file feature. Strategy:
//   - Path: pure env-var manipulation, t.Setenv for auto-cleanup
//   - Load: write a temp yaml in t.TempDir() and point XDG_CONFIG_HOME at it
//   - Find / Names / ResolveSource: in-memory File values, no filesystem

package config

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// helper: write a yaml file in a temp dir and return the path. Mirrors
// Path() which appends node-latency/ + config.yaml, so the file lands
// where Load() expects it.
func writeTempConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	target := filepath.Join(dir, "node-latency", "config.yaml")
	if err := os.MkdirAll(filepath.Join(dir, "node-latency"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return target
}

func TestPath_UsesXDGFolder(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg-test")
	got, err := Path()
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	want := "/tmp/xdg-test/node-latency/config.yaml"
	if got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
}

func TestPath_XDGEmptyFallsBackToHomeDotConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no HOME: %v", err)
	}
	got, err := Path()
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	want := filepath.Join(home, ".config", "node-latency", "config.yaml")
	if got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
}

func TestPath_XDGUnsetFallsBackToHomeDotConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	os.Unsetenv("XDG_CONFIG_HOME")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no HOME: %v", err)
	}
	got, err := Path()
	if err != nil {
		t.Fatalf("Path: %v", err)
	}
	want := filepath.Join(home, ".config", "node-latency", "config.yaml")
	if got != want {
		t.Errorf("Path() = %q, want %q", got, want)
	}
}

func TestLoad_ParsesValidYAML(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: home
    url: https://airport-a.example.com/sub
    filter: '香港|HK'
    type: ss,vmess
`)
	f, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(f.Subscriptions) != 1 {
		t.Fatalf("want 1 sub, got %d", len(f.Subscriptions))
	}
	s := f.Subscriptions[0]
	if s.Name != "home" || s.URL != "https://airport-a.example.com/sub" {
		t.Errorf("parsed sub = %+v", s)
	}
	if s.Filter != "香港|HK" || s.Type != "ss,vmess" {
		t.Errorf("filter/type not preserved: %+v", s)
	}
}

func TestLoad_MultipleSubs(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: a
    url: https://a.example.com/sub
  - name: b
    url: https://b.example.com/sub
  - name: c
    url: https://c.example.com/sub
`)
	f, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(f.Subscriptions) != 3 {
		t.Fatalf("want 3 subs, got %d", len(f.Subscriptions))
	}
	if got := f.Names(); strings.Join(got, ",") != "a,b,c" {
		t.Errorf("Names order = %v, want [a b c]", got)
	}
}

func TestLoad_AcceptsEmptySubscriptionList(t *testing.T) {
	writeTempConfig(t, "subscription: []\n")
	f, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(f.Subscriptions) != 0 {
		t.Errorf("want 0 subs, got %d", len(f.Subscriptions))
	}
}

func TestLoad_AcceptsMissingSubscriptionField(t *testing.T) {
	writeTempConfig(t, "# nothing here\n")
	f, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(f.Subscriptions) != 0 {
		t.Errorf("want 0 subs, got %d", len(f.Subscriptions))
	}
}

func TestLoad_MissingFileIsOK(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f, err := Load()
	if err != nil {
		t.Fatalf("Load (missing file): %v", err)
	}
	if len(f.Subscriptions) != 0 {
		t.Errorf("want 0 subs when file absent, got %d", len(f.Subscriptions))
	}
}

func TestLoad_RejectsInvalidYAML(t *testing.T) {
	writeTempConfig(t, "subscription: [unclosed\n  : :\n")
	_, err := Load()
	if err == nil {
		t.Fatal("want parse error, got nil")
	}
	if !strings.Contains(err.Error(), "parse config") {
		t.Errorf("error should mention 'parse config', got %q", err)
	}
}

func TestLoad_RejectsDuplicateNames(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: foo
    url: https://a.example.com/sub
  - name: foo
    url: https://b.example.com/sub
`)
	_, err := Load()
	if err == nil {
		t.Fatal("want duplicate-name error, got nil")
	}
	if !strings.Contains(err.Error(), `duplicate subscription name`) {
		t.Errorf("error should mention 'duplicate', got %q", err)
	}
}

func TestLoad_RejectsEmptyName(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: ""
    url: https://a.example.com/sub
`)
	_, err := Load()
	if err == nil {
		t.Fatal("want empty-name error, got nil")
	}
	if !strings.Contains(err.Error(), "empty name") {
		t.Errorf("error should mention 'empty name', got %q", err)
	}
}

func TestLoad_RejectsEmptyURL(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: foo
    url: ""
`)
	_, err := Load()
	if err == nil {
		t.Fatal("want empty-url error, got nil")
	}
	if !strings.Contains(err.Error(), "empty url") {
		t.Errorf("error should mention 'empty url', got %q", err)
	}
}

func TestLoad_OptionalFieldsOmitted(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: minimal
    url: https://a.example.com/sub
`)
	f, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := f.Subscriptions[0]
	if s.Filter != "" || s.ExcludeFilter != "" || s.Type != "" {
		t.Errorf("optional fields should be empty, got %+v", s)
	}
}

func TestLoad_RespectsCap(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "node-latency"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	big := strings.Repeat("x", MaxConfigBytes+1)
	if err := os.WriteFile(filepath.Join(dir, "node-latency", "config.yaml"), []byte(big), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, err := Load()
	if err == nil {
		t.Fatal("want too-large error, got nil")
	}
	if !strings.Contains(err.Error(), "too large") {
		t.Errorf("error should mention 'too large', got %q", err)
	}
}

func TestLoad_UnicodeName(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: "🇺🇸美国HY2"
    url: https://a.example.com/sub
`)
	f, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if f.Subscriptions[0].Name != "🇺🇸美国HY2" {
		t.Errorf("unicode name not preserved: %q", f.Subscriptions[0].Name)
	}
}

func TestLoad_TrimsWhitespaceOnAllFields(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: "  home  "
    url: "  https://a.example.com/sub  "
    filter: "  香港|HK  "
    excludeFilter: "  测试  "
    type: "  ss  "
`)
	f, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	s := f.Subscriptions[0]
	if s.Name != "home" || s.URL != "https://a.example.com/sub" {
		t.Errorf("name/url not trimmed: %+v", s)
	}
	if s.Filter != "香港|HK" || s.ExcludeFilter != "测试" || s.Type != "ss" {
		t.Errorf("filter/exclude/type not trimmed: %+v", s)
	}
}

func TestLoad_DuplicateAfterTrim(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: "  foo  "
    url: https://a.example.com/sub
  - name: "foo"
    url: https://b.example.com/sub
`)
	_, err := Load()
	if err == nil {
		t.Fatal("want duplicate-after-trim error, got nil")
	}
	if !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("error should mention 'duplicate', got %q", err)
	}
}

func TestLoad_EmptyAfterTrimName(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: "   "
    url: https://a.example.com/sub
`)
	_, err := Load()
	if err == nil {
		t.Fatal("want empty-after-trim error, got nil")
	}
	if !strings.Contains(err.Error(), "empty name") {
		t.Errorf("error should mention 'empty name', got %q", err)
	}
}

func TestLoad_NamesCaseSensitive(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: Home
    url: https://a.example.com/sub
  - name: home
    url: https://b.example.com/sub
`)
	f, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(f.Subscriptions) != 2 {
		t.Fatalf("case-sensitive: want 2 subs, got %d", len(f.Subscriptions))
	}
	if _, ok := f.Find("Home"); !ok {
		t.Error("Find(Home) should succeed")
	}
	if _, ok := f.Find("home"); !ok {
		t.Error("Find(home) should succeed (case-sensitive but distinct)")
	}
}

func TestFind_ResolvesExisting(t *testing.T) {
	f := File{Subscriptions: []Subscription{
		{Name: "a", URL: "https://a"},
		{Name: "b", URL: "https://b"},
		{Name: "c", URL: "https://c"},
	}}
	s, ok := f.Find("b")
	if !ok {
		t.Fatal("Find(b) should succeed")
	}
	if s.URL != "https://b" {
		t.Errorf("Find(b) = %+v, want URL=https://b", s)
	}
}

func TestFind_NotFound(t *testing.T) {
	f := File{Subscriptions: []Subscription{{Name: "a", URL: "https://a"}}}
	if _, ok := f.Find("missing"); ok {
		t.Error("Find(missing) should return false")
	}
}

func TestNames_OrderPreserved(t *testing.T) {
	f := File{Subscriptions: []Subscription{
		{Name: "c", URL: ""},
		{Name: "a", URL: ""},
		{Name: "b", URL: ""},
	}}
	got := f.Names()
	want := []string{"c", "a", "b"}
	if len(got) != len(want) {
		t.Fatalf("Names len = %d, want %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("Names[%d] = %q, want %q", i, got[i], w)
		}
	}
}

func TestResolveSource_URLWins(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var buf bytes.Buffer
	r, err := ResolveSource(ResolveOpts{
		URL: "https://x", Subname: "y", FilePath: "z",
		Writer: &buf,
	})
	if err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
	if r.Source != "https://x" || r.IsFile {
		t.Errorf("expected https://x + IsFile=false, got %+v", r)
	}
	if r.Sub != nil {
		t.Errorf("Sub should be nil when -url used, got %+v", r.Sub)
	}
	if !strings.Contains(buf.String(), "warning") {
		t.Errorf("expected warning on -url+subname conflict, got %q", buf.String())
	}
	if !strings.Contains(buf.String(), `"y"`) {
		t.Errorf("warning should mention subname, got %q", buf.String())
	}
}

func TestResolveSource_URLWins_NoWriterIsSilent(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := ResolveSource(ResolveOpts{URL: "https://x", Subname: "y"})
	if err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
	if r.Source != "https://x" {
		t.Errorf("URL should win, got %+v", r)
	}
}

func TestResolveSource_SubnamePicksConfigSub(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: work
    url: https://work.example.com/sub
    filter: '公司|office'
  - name: home
    url: https://home.example.com/sub
`)
	r, err := ResolveSource(ResolveOpts{Subname: "work"})
	if err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
	if r.Source != "https://work.example.com/sub" {
		t.Errorf("wrong source: %+v", r)
	}
	if r.Sub == nil || r.Sub.Name != "work" {
		t.Errorf("Sub should point to 'work' sub, got %+v", r.Sub)
	}
	if r.Filter != "公司|office" {
		t.Errorf("filter should fall back to sub, got %q", r.Filter)
	}
}

func TestResolveSource_SubnameNotFoundListsAvailable(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: home
    url: https://a.example.com/sub
  - name: work
    url: https://b.example.com/sub
`)
	_, err := ResolveSource(ResolveOpts{Subname: "missing"})
	if err == nil {
		t.Fatal("want not-found error, got nil")
	}
	if !strings.Contains(err.Error(), `"missing"`) {
		t.Errorf("error should mention name, got %q", err)
	}
	if !strings.Contains(err.Error(), "home") || !strings.Contains(err.Error(), "work") {
		t.Errorf("error should list available names, got %q", err)
	}
}

func TestResolveSource_FileWinsWhenNoURLNoSubname(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	r, err := ResolveSource(ResolveOpts{FilePath: "./proxies.yaml"})
	if err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
	if !r.IsFile {
		t.Error("IsFile should be true when -file used")
	}
	if r.Source != "./proxies.yaml" {
		t.Errorf("source = %q, want ./proxies.yaml", r.Source)
	}
}

func TestResolveSource_NoSourceDies(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, err := ResolveSource(ResolveOpts{})
	if err == nil {
		t.Fatal("want 'must provide' error, got nil")
	}
	if !strings.Contains(err.Error(), "must provide") {
		t.Errorf("error should mention 'must provide', got %q", err)
	}
}

func TestResolveSource_CLIFilterOverridesConfig(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: home
    url: https://a.example.com/sub
    filter: '香港|HK'
`)
	r, err := ResolveSource(ResolveOpts{Subname: "home", Filter: "日本|JP"})
	if err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
	if r.Filter != "日本|JP" {
		t.Errorf("CLI filter should win, got %q", r.Filter)
	}
}

func TestResolveSource_EmptyCLIFilterUsesConfig(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: home
    url: https://a.example.com/sub
    filter: '香港|HK'
    excludeFilter: '测试'
    type: ss
`)
	r, err := ResolveSource(ResolveOpts{Subname: "home"})
	if err != nil {
		t.Fatalf("ResolveSource: %v", err)
	}
	if r.Filter != "香港|HK" {
		t.Errorf("filter should fall back to sub, got %q", r.Filter)
	}
	if r.ExcludeFilter != "测试" {
		t.Errorf("excludeFilter should fall back, got %q", r.ExcludeFilter)
	}
	if r.Type != "ss" {
		t.Errorf("type should fall back, got %q", r.Type)
	}
}

func TestPickValue_Unit(t *testing.T) {
	if got := pickValue("cli", "sub"); got != "cli" {
		t.Errorf("pickValue('cli','sub') = %q, want 'cli'", got)
	}
	if got := pickValue("", "sub"); got != "sub" {
		t.Errorf("pickValue('','sub') = %q, want 'sub'", got)
	}
	if got := pickValue("", ""); got != "" {
		t.Errorf("pickValue('','') = %q, want ''", got)
	}
}

func TestResolveSources_AllReturnsEverySubInOrder(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: home
    url: https://a.example.com/sub
  - name: work
    url: https://b.example.com/sub
  - name: backup
    url: https://c.example.com/sub
`)
	sources := ResolveSources(ResolveOpts{Subname: "all"})
	if len(sources) != 3 {
		t.Fatalf("len(sources)=%d, want 3", len(sources))
	}
	want := []string{"home", "work", "backup"}
	for i, s := range sources {
		if s.Err != nil {
			t.Errorf("sources[%d].Err=%v, want nil", i, s.Err)
		}
		if s.Sub == nil || s.Sub.Name != want[i] {
			t.Errorf("sources[%d] Sub.Name = %v, want %q", i, s.Sub, want[i])
		}
	}
}

func TestResolveSources_CommaListReturnsUserOrderWithPerElementErr(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: work
    url: https://b.example.com/sub
  - name: home
    url: https://a.example.com/sub
`)
	sources := ResolveSources(ResolveOpts{Subname: "home,missing,work"})
	if len(sources) != 3 {
		t.Fatalf("len(sources)=%d, want 3", len(sources))
	}
	if sources[0].Err != nil || sources[0].Sub == nil || sources[0].Sub.Name != "home" {
		t.Errorf("sources[0] = %+v, want home", sources[0])
	}
	if sources[1].Err == nil {
		t.Error("sources[1].Err = nil, want not-found error for 'missing'")
	}
	if sources[2].Err != nil || sources[2].Sub == nil || sources[2].Sub.Name != "work" {
		t.Errorf("sources[2] = %+v, want work", sources[2])
	}
}

func TestResolveSources_AllEmptyConfigReturnsErr(t *testing.T) {
	writeTempConfig(t, `subscription: []`+"\n")
	sources := ResolveSources(ResolveOpts{Subname: "all"})
	if len(sources) != 1 {
		t.Fatalf("len(sources)=%d, want 1", len(sources))
	}
	if sources[0].Err == nil {
		t.Error("sources[0].Err = nil, want 'no subscriptions' error")
	}
	if !strings.Contains(sources[0].Err.Error(), "no subscriptions") {
		t.Errorf("Err = %q, want 'no subscriptions'", sources[0].Err)
	}
}

func TestResolveSources_CommaWithAllRejects(t *testing.T) {
	writeTempConfig(t, `
subscription:
  - name: home
    url: https://a.example.com/sub
`)
	sources := ResolveSources(ResolveOpts{Subname: "home,all"})
	if len(sources) != 2 {
		t.Fatalf("len(sources)=%d, want 2", len(sources))
	}
	if sources[0].Err != nil || sources[0].Sub == nil || sources[0].Sub.Name != "home" {
		t.Errorf("sources[0] = %+v, want home", sources[0])
	}
	if sources[1].Err == nil {
		t.Error("sources[1].Err = nil, want 'all cannot be combined' error")
	}
}

func TestResolveSources_EmptySubnameWithNoSourceDies(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	sources := ResolveSources(ResolveOpts{})
	if len(sources) != 1 {
		t.Fatalf("len(sources)=%d, want 1", len(sources))
	}
	if sources[0].Err == nil {
		t.Error("sources[0].Err = nil, want 'must provide' error")
	}
}
