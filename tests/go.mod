module github.com/vicolby/daddy-menu/tests

go 1.26

require (
	github.com/vicolby/daddy-menu/core v0.0.0
	github.com/vicolby/daddy-menu/sdk v0.0.0
)

replace (
	github.com/vicolby/daddy-menu/core => ../core
	github.com/vicolby/daddy-menu/sdk => ../sdk
)
