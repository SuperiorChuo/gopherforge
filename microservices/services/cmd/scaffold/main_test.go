package main

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateServiceProducesValidCompliantSkeleton(t *testing.T) {
	dir := t.TempDir()
	spec, err := BuildServiceSpec("order-center", 8099, "")
	if err != nil {
		t.Fatalf("BuildServiceSpec: %v", err)
	}
	if spec.Pkg != "ordercenter" || spec.RoutePrefix != "/api/v1/order-center" || spec.SchemaName != "order_center_svc" {
		t.Fatalf("unexpected spec: %+v", spec)
	}

	created, err := GenerateService(dir, spec, false)
	if err != nil {
		t.Fatalf("GenerateService: %v", err)
	}
	if len(created) != 8 {
		t.Fatalf("expected 8 generated files, got %d (%v)", len(created), created)
	}

	// Verify every generated .go file parses cleanly.
	for _, rel := range created {
		full := filepath.Join(dir, rel)
		raw, err := os.ReadFile(full)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if strings.HasSuffix(rel, ".go") {
			if _, err := parser.ParseFile(token.NewFileSet(), full, raw, parser.AllErrors); err != nil {
				t.Fatalf("invalid Go syntax in %s: %v\n%s", rel, err, string(raw))
			}
		}
	}

	// Verify Dockerfile and Traefik deploy snippet markers.
	snippet, err := os.ReadFile(filepath.Join(dir, "order-center", "deploy.snippet.yml"))
	if err != nil {
		t.Fatalf("read deploy snippet: %v", err)
	}
	for _, want := range []string{
		"PathPrefix(`/api/v1/order-center`)",
		"auth-chain",
		"order_center_svc,public",
		"loadbalancer.server.port: \"8099\"",
	} {
		if !strings.Contains(string(snippet), want) {
			t.Fatalf("deploy snippet missing %q:\n%s", want, string(snippet))
		}
	}

	// Second call without --force must fail cleanly.
	if _, err := GenerateService(dir, spec, false); err == nil {
		t.Fatal("expected error when regenerating without force")
	}
}

func TestBuildServiceSpecValidation(t *testing.T) {
	if _, err := BuildServiceSpec("Bad_Name", 8099, ""); err == nil {
		t.Fatal("expected error for invalid name")
	}
	if _, err := BuildServiceSpec("billing", 80, ""); err == nil {
		t.Fatal("expected error for privileged port")
	}
}
