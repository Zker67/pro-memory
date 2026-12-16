// Command gen draws resources/icon.png (1024 by 1024) from brand/icon.svg. Run it from gui/:
//
//	go run ./brand/gen
package main

import (
	"fmt"
	"image/png"
	"os"

	"github.com/Zker67/pro-memory/gui/brand"
)

func main() {
	if err := run("resources/icon.png"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(path string) error {
	if u := brand.Logo.Unsupported(); len(u) > 0 {
		return fmt.Errorf("icon.svg uses what MyGo does not draw: %v", u)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, brand.Logo.Image(1024, 1024, nil)); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
