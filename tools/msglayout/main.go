// Command msglayout writes pkg/pumpx2/messages/layout/layouts.json: the cargo
// layout of every message class, derived from the Go message types and
// checked against them. Run it from the repository root after changing a
// message type:
//
//	go run ./tools/msglayout
package main

import (
	"flag"
	"fmt"
	"os"

	_ "github.com/jwoglom/faketandem/pkg/pumpx2/messages/all" // registers every message class
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/layout"
)

func main() {
	dir := flag.String("messages", "pkg/pumpx2/messages", "the messages package's directory")
	out := flag.String("o", "pkg/pumpx2/messages/layout/layouts.json", "the file to write")
	flag.Parse()

	layouts, err := layout.Infer(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "msglayout:", err)
		os.Exit(1)
	}
	data, err := layout.Marshal(layouts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "msglayout:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil { //nolint:gosec // a source file, readable like the rest
		fmt.Fprintln(os.Stderr, "msglayout:", err)
		os.Exit(1)
	}
	complete, parse, encode := 0, 0, 0
	for _, m := range layouts {
		if m.Complete {
			complete++
		}
		if m.ParseVerified {
			parse++
		}
		if m.EncodeVerified {
			encode++
		}
	}
	fmt.Printf("%s: %d messages, %d complete, %d parse verified, %d encode verified\n", *out, len(layouts), complete, parse, encode)
}
