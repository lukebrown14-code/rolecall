package documents

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func pdfPublishError(err error) error {
	var rename *os.LinkError
	if errors.As(err, &rename) && rename.Op == "rename" &&
		(errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)) {
		return &Failure{
			Kind:    ExternalFailed,
			Message: "Could not replace " + filepath.Base(rename.New) + ". If it is open in a PDF viewer, close it and build again.",
			Detail:  err.Error(),
			Err:     err,
		}
	}
	return unusable(err)
}
