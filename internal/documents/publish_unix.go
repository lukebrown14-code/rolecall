//go:build !windows

package documents

func pdfPublishError(err error, _ bool) error { return unusable(err) }

func pdfCleanupWarning(error) string { return "" }
