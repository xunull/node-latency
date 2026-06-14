// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Smoke test for main(): verify the binary starts and exits cleanly with
// the -h flag and that batch-mode flag interactions are validated.
// Heavyweight integration tests (resolution against a temp config, etc.)
// live in internal/config/config_test.go against the pure functions;
// this file just proves the binary wires up.

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestMainBinary_HelpFlag(t *testing.T) {
	bin := buildBinary(t)
	cmd := exec.Command(bin, "-h")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("-h should exit 0, got %v; output:\n%s", err, out.String())
	}
	combined := out.String()
	for _, want := range []string{"-url", "-subname", "-file", "-batch-concurrency"} {
		if !contains(combined, want) {
			t.Errorf("help text should mention %q, got:\n%s", want, combined)
		}
	}
}

func TestMainBinary_BatchAllRejectsOutputJSON(t *testing.T) {
	bin := buildBinary(t)
	cmd := exec.Command(bin, "-subname", "all", "-output", "json")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err == nil {
		t.Fatalf("-subname all -output json should fail; output:\n%s", out.String())
	}
	if !contains(out.String(), "batch mode is incompatible with -output json") {
		t.Errorf("error should mention batch+json incompatibility, got:\n%s", out.String())
	}
}

func TestMainBinary_BatchAllRejectsWatch(t *testing.T) {
	bin := buildBinary(t)
	cmd := exec.Command(bin, "-subname", "all", "-watch", "5s")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err == nil {
		t.Fatalf("-subname all -watch should fail; output:\n%s", out.String())
	}
	if !contains(out.String(), "incompatible with -watch") {
		t.Errorf("error should mention batch+watch incompatibility, got:\n%s", out.String())
	}
}

func TestMainBinary_BatchAllRejectsAPI(t *testing.T) {
	bin := buildBinary(t)
	cmd := exec.Command(bin, "-subname", "all", "-api", ":18889")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err == nil {
		t.Fatalf("-subname all -api should fail; output:\n%s", out.String())
	}
	if !contains(out.String(), "batch mode is incompatible with -api") {
		t.Errorf("error should mention batch+api incompatibility, got:\n%s", out.String())
	}
}

func TestMainBinary_BatchMixedFormRejects(t *testing.T) {
	bin := buildBinary(t)
	cmd := exec.Command(bin, "-subname", "home,all")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err == nil {
		t.Fatalf("-subname home,all should fail; output:\n%s", out.String())
	}
	if !contains(out.String(), "cannot mix 'all' with comma-separated") {
		t.Errorf("error should mention mixed form, got:\n%s", out.String())
	}
}

func TestMainBinary_BatchAllRendersThreeSections(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "node-latency")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "config.yaml")
	cfgBody := `subscription:
  - name: home
    url: http://127.0.0.1:1/never
  - name: work
    url: http://127.0.0.1:1/never
  - name: backup
    url: http://127.0.0.1:1/never
`
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-subname", "all")
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+dir)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	// All three subs will fail to fetch (port 1 always refused), so the
	// binary should still exit 0 with three ✗ placeholders.
	if err := cmd.Run(); err != nil {
		t.Fatalf("-subname all should exit 0 even with fetch failures, got %v; output:\n%s", err, out.String())
	}
	got := out.String()
	for _, name := range []string{"home", "work", "backup"} {
		section := "━━ " + name + " ━━"
		if !contains(got, section) {
			t.Errorf("missing section %q in:\n%s", section, got)
		}
	}
	for _, sub := range []string{"✗ home", "✗ work", "✗ backup"} {
		if !contains(got, sub) {
			t.Errorf("missing placeholder %q in:\n%s", sub, got)
		}
	}
}

func TestMainBinary_CommaListRejectsUnknownWithAvailable(t *testing.T) {
	bin := buildBinary(t)
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "node-latency")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "config.yaml")
	cfgBody := `subscription:
  - name: home
    url: http://127.0.0.1:1/never
  - name: work
    url: http://127.0.0.1:1/never
`
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "-subname", "home,missing,work")
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+dir)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	// Run exits 0 (per D4: failed subs are placeholders, not fatal).
	if err := cmd.Run(); err != nil {
		t.Fatalf("comma-list with one unknown should still exit 0, got %v; output:\n%s", err, out.String())
	}
	got := out.String()
	if !contains(got, "✗ missing") {
		t.Errorf("missing placeholder for 'missing' in:\n%s", got)
	}
	if !contains(got, "home") || !contains(got, "work") {
		t.Errorf("home/work sections missing in:\n%s", got)
	}
}

func buildBinary(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "node-latency-test")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func contains(haystack, needle string) bool {
	return bytes.Contains([]byte(haystack), []byte(needle))
}
