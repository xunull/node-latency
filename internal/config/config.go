// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Read named subscriptions from ~/.config/node-latency/config.yaml so a user
// with 2-3 subscriptions they cycle through doesn't have to retype the URL
// + filter + type combination on every invocation.
//
// Schema:
//
//	subscription:
//	  - name: home
//	    url: https://airport-a.example.com/sub
//	    filter: '香港|HK|🇭🇰'        # optional
//	    excludeFilter: '测试|过期'    # optional
//	    type: ss,vmess                 # optional
//
// CLI flags override config values per the user-stated precedence rule:
// -url > -subname(config) > -file > error. Within a chosen source, CLI
// -filter / -exclude-filter / -type win when set (non-empty); otherwise the
// matching sub field applies. See design doc at
// local-docs/design-config-file.md for the full rationale.

package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// MaxConfigBytes caps the size of the config file. node-latency's mihomo
// config parser uses 32 MiB (see internal/source/source.go MaxBodyBytes) but
// a few hundred bytes is plenty for 3-5 named subscriptions; 64 KiB is
// generous and defends against an accidentally-large file.
const MaxConfigBytes = 64 * 1024

// Subscription is one entry in the config's subscription list.
type Subscription struct {
	Name          string `yaml:"name"`
	URL           string `yaml:"url"`
	Filter        string `yaml:"filter,omitempty"`
	ExcludeFilter string `yaml:"excludeFilter,omitempty"`
	Type          string `yaml:"type,omitempty"`
}

// File is the loaded+validated config. Subscriptions may be empty.
type File struct {
	Subscriptions []Subscription
}

// Path returns the canonical location of the config file. It honors
// $XDG_CONFIG_HOME (Linux) and falls back to $HOME/.config (macOS / unset
// XDG). Returns an error only if HOME is also unset — the file itself
// may not exist (Load handles that case).
func Path() (string, error) {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "node-latency", "config.yaml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("could not determine config path: %w", err)
	}
	return filepath.Join(home, ".config", "node-latency", "config.yaml"), nil
}

// Load reads, validates, and trims the config file. A missing file is
// treated as an empty config (no error). All string fields are TrimSpace'd
// before the empty / duplicate checks so " home" and "home " resolve to the
// same subscription name and config editor artifacts (stray spaces, tabs)
// don't make the file unparseable.
func Load() (File, error) {
	path, err := Path()
	if err != nil {
		return File{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return File{}, nil
		}
		return File{}, fmt.Errorf("stat config %s: %w", path, err)
	}
	if info.Size() > MaxConfigBytes {
		return File{}, fmt.Errorf("config file too large: %d bytes, max %d", info.Size(), MaxConfigBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return File{}, fmt.Errorf("read config %s: %w", path, err)
	}
	var raw struct {
		Subscriptions []Subscription `yaml:"subscription"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return File{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	seen := make(map[string]struct{}, len(raw.Subscriptions))
	for i := range raw.Subscriptions {
		sub := &raw.Subscriptions[i]
		sub.Name = strings.TrimSpace(sub.Name)
		sub.URL = strings.TrimSpace(sub.URL)
		sub.Filter = strings.TrimSpace(sub.Filter)
		sub.ExcludeFilter = strings.TrimSpace(sub.ExcludeFilter)
		sub.Type = strings.TrimSpace(sub.Type)
		if sub.Name == "" {
			return File{}, fmt.Errorf("subscription at index %d has empty name", i)
		}
		if sub.URL == "" {
			return File{}, fmt.Errorf("subscription %q has empty url", sub.Name)
		}
		if _, dup := seen[sub.Name]; dup {
			return File{}, fmt.Errorf("duplicate subscription name: %q", sub.Name)
		}
		seen[sub.Name] = struct{}{}
	}
	return File{Subscriptions: raw.Subscriptions}, nil
}

// Find returns the subscription with the given name. Match is exact
// (post-TrimSpace) — the user is responsible for the right name on the CLI.
func (f File) Find(name string) (Subscription, bool) {
	for _, s := range f.Subscriptions {
		if s.Name == name {
			return s, true
		}
	}
	return Subscription{}, false
}

// Names returns subscription names in file order. Used in the
// "subscription X not found; available: [a, b, c]" error message.
func (f File) Names() []string {
	out := make([]string, len(f.Subscriptions))
	for i, s := range f.Subscriptions {
		out[i] = s.Name
	}
	return out
}

// ResolveOpts is the input to ResolveSource. All fields come straight from
// the parsed CLI flags; passing them through a struct (rather than 6 args)
// keeps main.go's wiring and the tests symmetric.
type ResolveOpts struct {
	URL      string // -url value
	Subname  string // -subname value (requires -url to be empty)
	FilePath string // -file value (requires -url and -subname to be empty)
	Filter        string // -filter value; CLI override beats sub's filter when non-empty
	ExcludeFilter string // -exclude-filter value
	Type          string // -type value
	Writer        io.Writer // for the -url+subname conflict warning; nil = silent
}

// ResolveResult is the output of ResolveSource. Source is the URL to fetch
// (when IsFile is false) or the path to read (when IsFile is true). Sub is
// non-nil only when -subname was used, so callers can surface which
// subscription the run came from. Filter/ExcludeFilter/Type are the
// effective values: CLI override when non-empty, otherwise the sub's value.
type ResolveResult struct {
	Source        string
	IsFile        bool
	Sub           *Subscription
	Filter        string
	ExcludeFilter string
	Type          string
}

// ResolveSource applies the "first-match wins" precedence: -url beats
// -subname beats -file. When both -url and -subname are set, -url wins and
// a warning is written to opts.Writer (no exit). If none of the three is
// set, returns a "must provide" error.
func ResolveSource(opts ResolveOpts) (ResolveResult, error) {
	if opts.URL != "" {
		if opts.Subname != "" && opts.Writer != nil {
			fmt.Fprintf(opts.Writer, "warning: -url takes precedence over -subname %q, ignoring -subname\n", opts.Subname)
		}
		return ResolveResult{
			Source:        opts.URL,
			Filter:        opts.Filter,
			ExcludeFilter: opts.ExcludeFilter,
			Type:          opts.Type,
		}, nil
	}
	if opts.Subname != "" {
		cfg, err := Load()
		if err != nil {
			return ResolveResult{}, err
		}
		sub, ok := cfg.Find(opts.Subname)
		if !ok {
			return ResolveResult{}, fmt.Errorf("subscription %q not found; available: %v", opts.Subname, cfg.Names())
		}
		return ResolveResult{
			Source:        sub.URL,
			Sub:           &sub,
			Filter:        pickValue(opts.Filter, sub.Filter),
			ExcludeFilter: pickValue(opts.ExcludeFilter, sub.ExcludeFilter),
			Type:          pickValue(opts.Type, sub.Type),
		}, nil
	}
	if opts.FilePath != "" {
		return ResolveResult{
			Source:        opts.FilePath,
			IsFile:        true,
			Filter:        opts.Filter,
			ExcludeFilter: opts.ExcludeFilter,
			Type:          opts.Type,
		}, nil
	}
	return ResolveResult{}, errors.New("must provide -url, -subname, or -file")
}

// pickValue returns the CLI value when set (non-empty), otherwise the
// config sub's value. Empty is treated as "user didn't set this on CLI,
// fall back to config" — a side effect of Go's flag.String defaulting to "".
// Users who need to explicitly clear a config filter can edit the config
// or set the corresponding value to a no-op like `.*`.
func pickValue(cli, fromSub string) string {
	if cli != "" {
		return cli
	}
	return fromSub
}
