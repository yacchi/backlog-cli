package cmdutil

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestDryRunAddFlagAndIsDryRun(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	AddDryRunFlag(cmd)

	if IsDryRun(cmd) {
		t.Fatal("IsDryRun returned true before the flag was set")
	}
	if err := cmd.ParseFlags([]string{"--dry-run"}); err != nil {
		t.Fatalf("ParseFlags() error = %v", err)
	}
	if !IsDryRun(cmd) {
		t.Fatal("IsDryRun returned false after --dry-run was set")
	}
}

func TestDryRunIsDryRunWithoutFlag(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	if IsDryRun(cmd) {
		t.Fatal("IsDryRun returned true for a command without the flag")
	}
}

func TestDryRunIsDryRunFalseValue(t *testing.T) {
	cmd := &cobra.Command{Use: "test"}
	AddDryRunFlag(cmd)
	if err := cmd.ParseFlags([]string{"--dry-run=false"}); err != nil {
		t.Fatalf("ParseFlags() error = %v", err)
	}
	if IsDryRun(cmd) {
		t.Fatal("IsDryRun returned true for --dry-run=false")
	}
}

func TestDryRunOutputDryRun(t *testing.T) {
	var got bytes.Buffer
	req := DryRunRequest{
		Method: "POST",
		Path:   "/api/v2/issues",
		Params: map[string]any{"summary": "s"},
	}
	if err := OutputDryRun(&got, req); err != nil {
		t.Fatalf("OutputDryRun() error = %v", err)
	}

	want := "{\n" +
		"  \"dryRun\": true,\n" +
		"  \"method\": \"POST\",\n" +
		"  \"path\": \"/api/v2/issues\",\n" +
		"  \"params\": {\n" +
		"    \"summary\": \"s\"\n" +
		"  }\n" +
		"}\n"
	if got.String() != want {
		t.Errorf("OutputDryRun() = %q, want %q", got.String(), want)
	}
	if req.DryRun {
		t.Fatal("OutputDryRun mutated the request")
	}
	if !strings.HasSuffix(got.String(), "\n") || strings.HasSuffix(got.String(), "\n\n") {
		t.Fatal("OutputDryRun did not end with a single newline")
	}
}

func TestDryRunOutputDryRunOmitsEmptyFields(t *testing.T) {
	var got bytes.Buffer
	if err := OutputDryRun(&got, DryRunRequest{Method: "DELETE", Path: "/api/v2/issues/TEST-1"}); err != nil {
		t.Fatalf("OutputDryRun() error = %v", err)
	}
	for _, field := range []string{"params", "target", "existing", "notes"} {
		if strings.Contains(got.String(), "\""+field+"\"") {
			t.Errorf("OutputDryRun() included empty field %q: %s", field, got.String())
		}
	}
}
