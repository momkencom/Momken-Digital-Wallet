package reconciliation

import (
	"encoding/csv"
	"io"
)

// WriteCSV exports only stable references and finding codes; it deliberately
// excludes customer identifiers, wallet IDs, balances, and internal Blnk IDs.
func WriteCSV(w io.Writer, preview Preview) error {
	writer := csv.NewWriter(w)
	if err := writer.Write([]string{"reference", "finding"}); err != nil {
		return err
	}
	for _, finding := range preview.Findings {
		if err := writer.Write([]string{finding.Reference, string(finding.Finding)}); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}
