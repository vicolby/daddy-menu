module github.com/vicolby/daddy-menu/tests

go 1.26.0

require (
	github.com/vicolby/daddy-menu/core v0.0.0
	github.com/vicolby/daddy-menu/sdk v0.0.0
)

require (
	github.com/tetratelabs/wazero v1.12.0 // indirect
	github.com/vicolby/daddy-menu/extensions v0.0.0 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

replace (
	github.com/vicolby/daddy-menu/core => ../core
	github.com/vicolby/daddy-menu/extensions => ../extensions
	github.com/vicolby/daddy-menu/sdk => ../sdk
)
