package documents

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func pdfPublishError(err error, resumeUpdated bool) error {
	var rename *os.LinkError
	if errors.As(err, &rename) && rename.Op == "rename" &&
		blockedPDF(err) {
		message := "Could not replace " + filepath.Base(rename.New) + ". If it is open in a PDF viewer, close it and build again."
		if resumeUpdated {
			message = "The Resume was updated. " + message
		}
		return &Failure{
			Kind:    ExternalFailed,
			Message: message,
			Detail:  err.Error(),
			Err:     err,
		}
	}
	return halfPublished(err, resumeUpdated)
}

func pdfCleanupWarning(err error) string {
	var remove *os.PathError
	if errors.As(err, &remove) && blockedPDF(err) {
		return "The new PDF was saved. If " + filepath.Base(remove.Path) + " is open in a PDF viewer, close it and build again to remove the old copy."
	}
	return ""
}

func blockedPDF(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}
