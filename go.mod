module github.com/iamnikolie/zmina

go 1.27.0

toolchain go1.27.5

require (
	github.com/creack/pty v1.1.24
	github.com/gorilla/websocket v1.5.3
	github.com/pelletier/go-toml/v2 v2.4.3
	github.com/spf13/cobra v1.10.2
	github.com/spf13/pflag v1.1.0
	github.com/stretchr/testify v1.12.1
	github.com/yuin/goldmark v1.8.8
	golang.org/x/image v0.49.0
	golang.org/x/sys v0.51.0
	golang.org/x/term v0.49.0
	gopkg.in/yaml.v3 v3.0.1
	rsc.io/qr v0.2.0
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
)

tool (
	github.com/iamnikolie/zmina/tools/testshard
	github.com/iamnikolie/zmina/tools/testturn
)
