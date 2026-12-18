package mcp

type evidenceInput struct {
	Text        string `json:"text"`
	Source      string `json:"source"`
	Basis       string `json:"basis" jsonschema:"explicit or confirmed by the Owner"`
	Application string `json:"application,omitempty"`
}

type evidenceResult struct {
	ID int64 `json:"id"`
}

func (w *writer) captureEvidence(in evidenceInput) (evidenceResult, error) {
	if in.Application != "" {
		if _, err := w.application(in.Application); err != nil {
			return evidenceResult{}, err
		}
	}
	id, err := w.store.CaptureEvidence(in.Text, in.Source, in.Application, in.Basis)
	if err != nil {
		return evidenceResult{}, &Error{Code: Refused, Reason: "Provide a sourced explicit or Owner-confirmed professional fact."}
	}
	return evidenceResult{ID: id}, nil
}
