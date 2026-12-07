// Command probe exercises the public packages from an external engineering module.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"os"
	"runtime"

	foundation "github.com/zanelyn/go-foundation"
	"github.com/zanelyn/go-foundation/architecture"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 2 {
		log.Fatal("usage: probe assets|architecture")
	}
	switch os.Args[1] {
	case "assets":
		files := foundation.Assets()
		hashes := make(map[string]string)
		err := fs.WalkDir(files, ".", func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := fs.ReadFile(files, path)
			if err == nil {
				hashes[path] = fmt.Sprintf("%x", sha256.Sum256(data))
			}
			return err
		})
		if err != nil {
			log.Fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(hashes); err != nil {
			log.Fatal(err)
		}
	case "architecture":
		modules := []architecture.Module{
			{Directory: ".", Path: "consumer.example/product", Packages: []architecture.Package{
				{Directory: architecture.Exact("."), Closure: &architecture.Access{}},
			}},
			{Directory: "engineering", Path: "consumer.example/product/engineering", Packages: []architecture.Package{
				{Directory: architecture.Exact("."), Imports: architecture.Access{Allow: []architecture.Scope{
					architecture.Exact("github.com/zanelyn/go-foundation"),
					architecture.Exact("github.com/zanelyn/go-foundation/architecture"),
				}}},
			}},
		}
		policy := architecture.Policy{Modules: modules, Independent: true, Targets: []architecture.Target{{OS: runtime.GOOS, Arch: runtime.GOARCH}}}
		if err := architecture.Check(context.Background(), "..", policy, os.Stdout); err != nil {
			log.Fatal(err)
		}
	default:
		log.Fatal("unknown probe")
	}
}
