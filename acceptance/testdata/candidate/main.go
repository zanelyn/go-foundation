// Command candidate builds a module archive from an isolated Git tree.
package main

import (
	"errors"
	"log"
	"os"

	"golang.org/x/mod/module"
	"golang.org/x/mod/zip"
)

func main() {
	if len(os.Args) != 6 {
		log.Fatal("usage: candidate MODULE VERSION REPO TREE OUTPUT")
	}
	version := module.Version{Path: os.Args[1], Version: os.Args[2]}
	if err := module.Check(version.Path, version.Version); err != nil {
		log.Fatal(err)
	}
	archive, err := os.Create(os.Args[5])
	if err != nil {
		log.Fatal(err)
	}
	if err := errors.Join(zip.CreateFromVCS(archive, version, os.Args[3], os.Args[4], ""), archive.Close()); err != nil {
		log.Fatal(err)
	}
}
