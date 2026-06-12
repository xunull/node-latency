package convert

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestConvertsV2Ray(t *testing.T) {
	ssURI := "ss://YWVzLTI1Ni1nY206dGVzdHBhc3M=@example.com:8388#Test-SS"
	encoded := base64.StdEncoding.EncodeToString([]byte(ssURI))
	result, err := ConvertsV2Ray([]byte(encoded))
	if err != nil {
		t.Fatalf("ConvertsV2Ray failed: %v", err)
	}
	if len(result) != 1 {
		t.Fatalf("expected 1 proxy, got %d", len(result))
	}
	p := result[0]
	if p["name"] != "Test-SS" {
		t.Errorf("name = %v, want Test-SS", p["name"])
	}
	if p["type"] != "ss" {
		t.Errorf("type = %v, want ss", p["type"])
	}
	if p["server"] != "example.com" {
		t.Errorf("server = %v, want example.com", p["server"])
	}
	if p["port"] != "8388" {
		t.Errorf("port = %v, want 8388", p["port"])
	}
	if p["cipher"] != "aes-256-gcm" {
		t.Errorf("cipher = %v, want aes-256-gcm", p["cipher"])
	}
}

func TestConvertsV2Ray_Multiple(t *testing.T) {
	lines := []string{
		"ss://YWVzLTI1Ni1nY206dGVzdA==@a.com:1#node1",
		"vmess://eyJ2IjoiMiIsInBzIjoibm9kZTIiLCJhZGQiOiJiLmNvbSIsInBvcnQiOiI0NDQiLCJpZCI6InV1aWQiLCJhaWQiOiIwIn0=",
		"trojan://password@c.com:443?sni=example.com#node3",
	}
	buf := []byte(strings.Join(lines, "\n"))
	result, err := ConvertsV2Ray(buf)
	if err != nil {
		t.Fatalf("ConvertsV2Ray failed: %v", err)
	}
	if len(result) != 3 {
		t.Fatalf("expected 3 proxies, got %d", len(result))
	}
	types := []string{
		result[0]["type"].(string),
		result[1]["type"].(string),
		result[2]["type"].(string),
	}
	if types[0] != "ss" || types[1] != "vmess" || types[2] != "trojan" {
		t.Errorf("types = %v, want [ss vmess trojan]", types)
	}
}

func TestDecodeBase64(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"SGVsbG8=", "Hello"},
		{"SGVsbG8", "Hello"},
		{"not-base64-!!", "not-base64-!!"},
	}
	for _, tc := range tests {
		got := string(DecodeBase64([]byte(tc.input)))
		if got != tc.expected {
			t.Errorf("DecodeBase64(%q) = %q, want %q", tc.input, got, tc.expected)
		}
	}
}

func TestUniqueName(t *testing.T) {
	names := map[string]int{}
	if got := uniqueName(names, "test"); got != "test" {
		t.Errorf("first call: got %q, want test", got)
	}
	if got := uniqueName(names, "test"); got != "test-01" {
		t.Errorf("second call: got %q, want test-01", got)
	}
	if got := uniqueName(names, "test"); got != "test-02" {
		t.Errorf("third call: got %q, want test-02", got)
	}
	_ = base64.StdEncoding
}
