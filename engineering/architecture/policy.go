package main

import "github.com/zanelyn/go-foundation/architecture"

const modulePath = "github.com/zanelyn/go-foundation"

func projectPolicy() architecture.Policy {
	exact := architecture.Exact
	standard := &architecture.Access{}
	publicAPI := &architecture.Access{Deny: []architecture.Scope{exact("unsafe")}}
	assets := &architecture.Access{Allow: []architecture.Scope{exact(modulePath)}}
	checker := &architecture.Access{Allow: []architecture.Scope{exact(modulePath + "/architecture")}}
	platform := &architecture.Access{Allow: []architecture.Scope{exact("golang.org/x/sys/windows")}}
	return architecture.Policy{
		Independent: true,
		Targets:     []architecture.Target{{OS: "linux", Arch: "amd64"}, {OS: "windows", Arch: "amd64"}, {OS: "darwin", Arch: "amd64"}},
		Modules: []architecture.Module{{
			Directory: ".", Path: modulePath, RequireClosure: true, RequirePublicAPI: true,
			Packages: []architecture.Package{
				{Directory: exact("."), Closure: standard, PublicAPI: publicAPI},
				{Directory: exact("architecture"), Closure: standard, PublicAPI: publicAPI},
				{Directory: exact("cmd/format"), Imports: *platform, Closure: platform, PublicAPI: publicAPI},
				{Directory: exact("cmd/foundation"), Imports: *assets, Closure: assets, PublicAPI: publicAPI},
				{Directory: exact("cmd/hooks"), Closure: standard, PublicAPI: publicAPI},
				{Directory: exact("engineering/architecture"), Imports: *checker, Closure: checker, PublicAPI: publicAPI},
			},
		}},
	}
}
