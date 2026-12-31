//go:build nogui

package testenv

// BuildTagArgs returns the -tags flag needed for a child `go build` to match whether this
// test binary was built with -tags nogui.
func BuildTagArgs() []string { return []string{"-tags", "nogui"} }
