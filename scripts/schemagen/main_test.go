package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/samanx10/brench/internal/cli"
)

// TestSchemaUpToDate fails when a config field changed without
// `go run ./scripts/schemagen`.
func TestSchemaUpToDate(t *testing.T) {
	got, err := os.ReadFile(filepath.Join("..", "..", cli.SchemaPath))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), cli.ConfigSchema()) {
		t.Fatalf("%s is stale: run `go run ./scripts/schemagen` from the repository root", cli.SchemaPath)
	}
}
