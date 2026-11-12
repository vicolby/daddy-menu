module github.com/vicolby/daddy-menu/core

go 1.26.0

require (
	github.com/vicolby/daddy-menu/extensions v0.0.0
	github.com/vicolby/daddy-menu/sdk v0.0.0
)

require golang.org/x/mod v0.43.0

replace (
	github.com/vicolby/daddy-menu/extensions => ../extensions
	github.com/vicolby/daddy-menu/sdk => ../sdk
)
