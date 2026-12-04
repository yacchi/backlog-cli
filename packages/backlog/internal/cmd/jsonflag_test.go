package cmd

import (
	"reflect"
	"testing"

	"github.com/spf13/cobra"
)

func TestNormalizeJSONFlag(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"multiple fields", []string{"issue", "list", "--json", "issueKey,summary"}, []string{"issue", "list", "--json=issueKey,summary"}},
		{"single field", []string{"issue", "list", "--json", "summary"}, []string{"issue", "list", "--json=summary"}},
		{"trailing", []string{"issue", "list", "--json"}, []string{"issue", "list", "--json"}},
		{"issue key", []string{"issue", "view", "--json", "PROJ-123"}, []string{"issue", "view", "--json", "PROJ-123"}},
		{"number", []string{"issue", "view", "--json", "12345"}, []string{"issue", "view", "--json", "12345"}},
		{"other flag", []string{"issue", "list", "--json", "--jq", ".x"}, []string{"issue", "list", "--json", "--jq", ".x"}},
		{"equals form", []string{"issue", "list", "--json=issueKey"}, []string{"issue", "list", "--json=issueKey"}},
		{"after double dash", []string{"api", "--", "--json", "issueKey"}, []string{"api", "--", "--json", "issueKey"}},
		{"capitalized", []string{"wiki", "view", "--json", "Home"}, []string{"wiki", "view", "--json", "Home"}},
		{"asterisk", []string{"issue", "list", "--json", "*"}, []string{"issue", "list", "--json", "*"}},
		{"japanese", []string{"wiki", "view", "--json", "日本語"}, []string{"wiki", "view", "--json", "日本語"}},
		{"empty", []string{}, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeJSONFlag(tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNormalizeJSONFlagDoesNotMutateInput(t *testing.T) {
	in := []string{"issue", "list", "--json", "issueKey,summary", "-p", "X"}
	orig := append([]string(nil), in...)
	_ = normalizeJSONFlag(in)
	if !reflect.DeepEqual(in, orig) {
		t.Errorf("input mutated: %v", in)
	}
}

func TestNormalizeJSONFlagWithCobraParsing(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantJSON string
		wantPos  []string
	}{
		{"fields", []string{"sub", "--json", "issueKey,summary"}, "issueKey,summary", []string{}},
		{"no value means all", []string{"sub", "--json"}, "*", []string{}},
		{"positional kept", []string{"sub", "--json", "PROJ-123"}, "*", []string{"PROJ-123"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotJSON string
			gotPos := []string{}
			root := &cobra.Command{Use: "root", SilenceUsage: true, SilenceErrors: true}
			root.PersistentFlags().String("json", "", "")
			root.PersistentFlags().Lookup("json").NoOptDefVal = "*"
			root.AddCommand(&cobra.Command{
				Use:  "sub",
				Args: cobra.ArbitraryArgs,
				RunE: func(cmd *cobra.Command, args []string) error {
					gotJSON, _ = cmd.Flags().GetString("json")
					gotPos = append(gotPos, args...)
					return nil
				},
			})
			root.SetArgs(normalizeJSONFlag(tt.args))
			if err := root.Execute(); err != nil {
				t.Fatal(err)
			}
			if gotJSON != tt.wantJSON {
				t.Errorf("json = %q, want %q", gotJSON, tt.wantJSON)
			}
			if !reflect.DeepEqual(gotPos, tt.wantPos) {
				t.Errorf("positional = %v, want %v", gotPos, tt.wantPos)
			}
		})
	}
}
