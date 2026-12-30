// Test-only PNG fixture generator using host Go QR encoder, not native ZXing decoder.
package main

import (
	"encoding/json"
	"fmt"
	"github.com/skip2/go-qrcode"
	"os"
	"path/filepath"
)

func main() {
	if len(os.Args) != 3 || filepath.Clean(os.Args[1]) == filepath.Clean(os.Args[2]) {
		fmt.Fprintln(os.Stderr, "Usage: qr-fixture invitation.json output.png")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Args[1])
	if err != nil || len(data) > 4096 || !json.Valid(data) {
		fmt.Fprintln(os.Stderr, "Invalid synthetic fixture JSON")
		os.Exit(2)
	}
	png, err := qrcode.Encode(string(data), qrcode.Medium, 640)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Could not encode fixture")
		os.Exit(1)
	}
	if err = os.WriteFile(os.Args[2], png, 0600); err != nil {
		fmt.Fprintln(os.Stderr, "Could not write fixture")
		os.Exit(1)
	}
}
