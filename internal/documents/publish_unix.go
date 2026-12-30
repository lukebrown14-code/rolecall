//go:build !windows

package documents

func pdfPublishError(err error) error { return unusable(err) }
