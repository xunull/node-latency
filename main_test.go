// Copyright (c) 2024 node-latency contributors.
// SPDX-License-Identifier: GPL-3.0
//
// Smoke test for main(): verify the binary starts and exits cleanly with
// the -h flag. Heavyweight integration tests (resolution against a temp
// config, etc.) live in internal/config/config_test.go against the pure
// functions; this file just proves the binary wires up.

package main

import (
	"bytes"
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
	for _, want := range []string{"-url", "-subname", "-file"} {
		if !contains(combined, want) {
			t.Errorf("help text should mention %q, got:\n%s", want, combined)
		}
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
