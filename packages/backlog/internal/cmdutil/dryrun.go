package cmdutil

import (
	"io"

	"github.com/spf13/cobra"
)

// AddDryRunFlag registers --dry-run on cmd.
func AddDryRunFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("dry-run", false, "Print the resolved request as JSON without sending it (no data is changed)")
}

// IsDryRun reports whether --dry-run is set on cmd.
func IsDryRun(cmd *cobra.Command) bool {
	f := cmd.Flags().Lookup("dry-run")
	if f == nil {
		return false
	}
	return f.Value.String() == "true"
}

// DryRunRequest is what --dry-run prints.
type DryRunRequest struct {
	DryRun   bool     `json:"dryRun"`
	Method   string   `json:"method"`
	Path     string   `json:"path"`
	Params   any      `json:"params,omitempty"`
	Target   any      `json:"target,omitempty"`
	Existing any      `json:"existing,omitempty"`
	Notes    []string `json:"notes,omitempty"`
}

// OutputDryRun writes req to w as pretty-printed JSON, forcing dryRun to true.
func OutputDryRun(w io.Writer, req DryRunRequest) error {
	req.DryRun = true
	return OutputJSON(w, req, JSONOutputOptions{Pretty: true})
}
