package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestVersionFlagDefault(t *testing.T) {
	cmd := exec.Command("go", "run", "./pacserver.go", "--version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("failed to run with --version: %v\nOutput: %s", err, string(out))
	}
	output := strings.TrimSpace(string(out))
	expected := "pacserver version dev"
	if output != expected {
		t.Errorf("expected %q, got %q", expected, output)
	}
}

func TestVersionFlagCustom(t *testing.T) {
	cmd := exec.Command("go", "run", "-ldflags=-X main.version=v1.2.3", "./pacserver.go", "--version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("failed to run with custom version: %v\nOutput: %s", err, string(out))
	}
	output := strings.TrimSpace(string(out))
	expected := "pacserver version v1.2.3"
	if output != expected {
		t.Errorf("expected %q, got %q", expected, output)
	}
}
