//go:build !windows

package documents

func pdfPublishError(err error, resumeUpdated bool) error { return halfPublished(err, resumeUpdated) }

func pdfCleanupWarning(error) string { return "" }
