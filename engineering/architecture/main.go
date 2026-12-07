// Command architecture checks this repository against its package policy.
package main

import (
	"context"
	"flag"
	"log"
	"os"

	"github.com/zanelyn/go-foundation/architecture"
)

func main() {
	logger := log.New(os.Stderr, "", 0)
	root := flag.String("root", ".", "repository root")
	flag.Parse()
	if flag.NArg() != 0 {
		logger.Fatal("unexpected positional arguments")
	}
	if err := architecture.Check(context.Background(), *root, projectPolicy(), os.Stdout); err != nil {
		logger.Fatal(err)
	}
}
