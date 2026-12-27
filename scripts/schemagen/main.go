// Command schemagen writes the JSON Schema of brench config files from the
// config types themselves (internal/cli.ConfigSchema):
//
//	go run ./scripts/schemagen          # rewrite schema/brench.schema.json
//	go run ./scripts/schemagen -check   # fail if it is stale (CI)
//
// Editors read the committed file through the yaml-language-server line
// that brench init and brench import write. Run it from the repository root
// after changing a config field.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/samanx10/brench/internal/cli"
)

func main() {
	check := flag.Bool("check", false, "do not write: fail if "+cli.SchemaPath+" is stale")
	flag.Parse()
	want := cli.ConfigSchema()
	if *check {
		got, err := os.ReadFile(cli.SchemaPath)
		if err != nil || !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
			fmt.Fprintf(os.Stderr, "schemagen: %s is stale, run `go run ./scripts/schemagen` and commit it\n", cli.SchemaPath)
			os.Exit(1)
		}
		return
	}
	if err := os.MkdirAll(filepath.Dir(cli.SchemaPath), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "schemagen:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(cli.SchemaPath, want, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "schemagen:", err)
		os.Exit(1)
	}
	fmt.Printf("schemagen: wrote %s\n", cli.SchemaPath)
}
