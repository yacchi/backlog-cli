package cmd

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ogen-go/ogen/validate"

	"github.com/yacchi/backlog-cli/packages/backlog/internal/api"
)

func errDisplayOgenErr(status int, body string) error {
	return fmt.Errorf("decode response: %w", &validate.UnexpectedStatusCodeError{
		StatusCode: status,
		Payload: &http.Response{
			StatusCode: status,
			Body:       io.NopCloser(strings.NewReader(body)),
		},
	})
}

func TestErrDisplayHandleError(t *testing.T) {
	body := `{"errors":[{"message":"No document.","code":6,"moreInfo":"unsupported markdown"}]}`
	tests := []struct {
		name string
		err  error
		want ExitCode
	}{
		{"ogen 404", errDisplayOgenErr(404, body), ExitNotFound},
		{"ogen 403", errDisplayOgenErr(403, body), ExitAuth},
		{"ogen 401", errDisplayOgenErr(401, body), ExitAuth},
		{"ogen 500", errDisplayOgenErr(500, body), ExitError},
		{"thin client 404", &api.APIError{StatusCode: 404}, ExitNotFound},
		{"generic", errors.New("boom"), ExitError},
		{"nil", nil, ExitOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HandleError(tt.err); got != tt.want {
				t.Errorf("HandleError() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestErrDisplayGetErrorMessage(t *testing.T) {
	tests := []struct {
		name string
		err  *api.APIError
		want string
	}{
		{"with moreInfo", &api.APIError{StatusCode: 404, Errors: []api.ErrorDetail{{Message: "No document.", MoreInfo: "unsupported markdown"}}}, "No document.: unsupported markdown"},
		{"without moreInfo", &api.APIError{StatusCode: 404, Errors: []api.ErrorDetail{{Message: "No document."}}}, "No document."},
		{"no errors", &api.APIError{StatusCode: 500}, "status 500"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := getErrorMessage(tt.err); got != tt.want {
				t.Errorf("getErrorMessage() = %q, want %q", got, tt.want)
			}
		})
	}
}
