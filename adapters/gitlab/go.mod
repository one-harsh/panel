module github.com/one-harsh/panel/adapters/gitlab

go 1.25.8

require (
	github.com/one-harsh/panel/adapters/internal v0.0.0
	github.com/one-harsh/panel/protocol v0.0.0
	github.com/stretchr/testify v1.11.1
)

require (
	github.com/davecgh/go-spew v1.1.1 // indirect
	github.com/pmezard/go-difflib v1.0.0 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.2 // indirect
	github.com/stretchr/objx v0.5.2 // indirect
	golang.org/x/text v0.14.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/one-harsh/panel/protocol => ../../protocol

replace github.com/one-harsh/panel/adapters/internal => ../internal
