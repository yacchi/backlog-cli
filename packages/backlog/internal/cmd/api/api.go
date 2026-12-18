package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	internalapi "github.com/yacchi/backlog-cli/packages/backlog/internal/api"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/cmdutil"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/config"
	"golang.org/x/term"
)

var (
	method      string
	rawFields   []string
	typedFields []string
	inputFile   string
	silent      bool
	includeResp bool
)

var supportedMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

func isHTTPMethod(s string) bool {
	return slices.Contains(supportedMethods, strings.ToUpper(s))
}

// APICmd is the root command for api operations
var APICmd = &cobra.Command{
	Use:   "api [METHOD] <endpoint>",
	Short: "Make an authenticated API request",
	Long: `Make an authenticated API request to the Backlog API.

The endpoint argument should be a full API path starting with /api/v2 (or other versions).
The path will be prefixed with "https://{space}.{domain}".

The HTTP method may be given as an optional first argument (GET, POST, PUT, PATCH, DELETE,
case-insensitive); it is equivalent to -X. When both are given they must agree.

Pass one or more -F/--field values in key=value format to add parameters.
The -F flag has type conversion based on value format:
  - integers and booleans (true/false) are sent as-is
  - values starting with @ are read from a file (use @- for stdin)
  - all other values are treated as strings
Use --raw-field to always send the value as a literal string.

Examples:
  # Get space information
  backlog api /api/v2/space

  # Get issues with query parameters
  backlog api /api/v2/issues -F "projectId[]=12345" -F "count=10"

  # Get comments of an issue, with the method as the first argument
  backlog api GET /api/v2/issues/PROJ-1/comments --jq '.[0].id'

  # Create an issue with POST (method names are case-insensitive)
  backlog api post /api/v2/issues -F projectId=1 -F summary=x

  # Create an issue with POST
  backlog api /api/v2/issues -X POST -F "projectId=12345" -F "summary=New Issue" -F "issueTypeId=1" -F "priorityId=3"

  # Read a field value from file
  backlog api /api/v2/issues -X POST -F "projectId=12345" -F "summary=Bug" -F "description=@body.txt"

  # Pass request body from stdin
  echo '{"name":"test"}' | backlog api /api/v2/projects -X POST --input -`,
	Args: cobra.RangeArgs(1, 2),
	RunE: runAPI,
}

func init() {
	if cmdutil.IsMCPMode() {
		APICmd.Long += `

NOTE (MCP server mode): This command cannot return binary data (file downloads).
Use the appropriate download subcommand with --link instead:
  backlog issue attachment download PROJ-123 42 --link
  backlog wiki attachment download 100 42 --link
  backlog file download 999 -p PROJ --link`
	}
	APICmd.Flags().StringVarP(&method, "method", "X", "GET", "HTTP method to use (GET, POST, PUT, PATCH, DELETE); may also be given as the first argument")
	APICmd.Flags().StringArrayVar(&rawFields, "raw-field", nil, "Add a string parameter in key=value format")
	APICmd.Flags().StringArrayVarP(&typedFields, "field", "F", nil, "Add a typed parameter in key=value format (integers, booleans auto-converted; @file reads value from file)")
	APICmd.Flags().StringVar(&inputFile, "input", "", "Read request body from file (use - for stdin)")
	APICmd.Flags().BoolVarP(&silent, "silent", "s", false, "Do not print response body")
	APICmd.Flags().BoolVarP(&includeResp, "include", "i", false, "Include response headers in output")
}

// resolveMethodAndEndpoint determines the effective HTTP method and endpoint from the
// positional arguments and the -X flag value. It performs no I/O.
func resolveMethodAndEndpoint(args []string, flagMethod string, flagChanged bool) (string, string, error) {
	var httpMethod, endpoint string

	switch len(args) {
	case 1:
		if isHTTPMethod(args[0]) {
			return "", "", fmt.Errorf("missing endpoint after method %s", strings.ToUpper(args[0]))
		}
		httpMethod = strings.ToUpper(flagMethod)
		endpoint = args[0]
	case 2:
		if !isHTTPMethod(args[0]) {
			return "", "", fmt.Errorf("invalid HTTP method \"%s\": expected one of %s", args[0], strings.Join(supportedMethods, ", "))
		}
		pos := strings.ToUpper(args[0])
		if flagChanged && strings.ToUpper(flagMethod) != pos {
			return "", "", fmt.Errorf("conflicting HTTP methods: %s (argument) and %s (-X)", pos, strings.ToUpper(flagMethod))
		}
		httpMethod = pos
		endpoint = args[1]
	default:
		return "", "", fmt.Errorf("accepts 1 or 2 arg(s), received %d", len(args))
	}

	if !slices.Contains(supportedMethods, httpMethod) {
		return "", "", fmt.Errorf("unsupported HTTP method: %s", httpMethod)
	}

	if !strings.HasPrefix(endpoint, "/") {
		endpoint = "/" + endpoint
	}

	return httpMethod, endpoint, nil
}

// buildParams parses -raw-field and -F values into query parameters (GET) or form data (other methods).
func buildParams(httpMethod string, raw, typed []string) (url.Values, url.Values, error) {
	queryParams := url.Values{}
	formData := url.Values{}

	addField := func(key, value string) {
		if httpMethod == "GET" {
			queryParams.Add(key, value)
		} else {
			formData.Add(key, value)
		}
	}

	// -f/--raw-field: string values as-is
	for _, field := range raw {
		parts := strings.SplitN(field, "=", 2)
		if len(parts) != 2 {
			return nil, nil, fmt.Errorf("invalid field format: %s (expected key=value)", field)
		}
		addField(parts[0], parts[1])
	}

	// -F/--field: type conversion (integers, booleans; @file reads from file)
	for _, field := range typed {
		parts := strings.SplitN(field, "=", 2)
		if len(parts) != 2 {
			return nil, nil, fmt.Errorf("invalid field format: %s (expected key=value)", field)
		}
		key, value := parts[0], parts[1]

		resolved, err := resolveTypedValue(value)
		if err != nil {
			return nil, nil, fmt.Errorf("field %s: %w", key, err)
		}
		addField(key, resolved)
	}

	return queryParams, formData, nil
}

func runAPI(cmd *cobra.Command, args []string) error {
	httpMethod, endpoint, err := resolveMethodAndEndpoint(args, method, cmd.Flags().Changed("method"))
	if err != nil {
		return err
	}

	client, cfg, err := cmdutil.GetAPIClient(cmd)
	if err != nil {
		return err
	}

	profile := cfg.CurrentProfile()

	queryParams, formData, err := buildParams(httpMethod, rawFields, typedFields)
	if err != nil {
		return err
	}

	// Handle input from file/stdin for request body
	var requestBody io.Reader
	if inputFile != "" {
		if inputFile == "-" {
			requestBody = os.Stdin
		} else {
			f, err := os.Open(inputFile)
			if err != nil {
				return fmt.Errorf("failed to open input file: %w", err)
			}
			defer func() { _ = f.Close() }()
			requestBody = f
		}
	}

	if cmdutil.IsMCPMode() && httpMethod == "GET" {
		if isBinaryEndpoint(endpoint) {
			apiPath := strings.TrimPrefix(endpoint, "/api/v2")
			meta := cmdutil.DownloadRedirect{
				Download: true,
				APIPath:  apiPath,
				Filename: filenameFromPath(apiPath),
			}
			// outputrule:allow json-encode MCP __download redirect protocol message, not command output
			return json.NewEncoder(os.Stdout).Encode(meta)
		}
	}

	ctx := cmd.Context()

	// Make the request
	resp, err := doRequest(ctx, client, httpMethod, endpoint, queryParams, formData, requestBody)
	if err != nil {
		return fmt.Errorf("API request failed: %w", err)
	}

	// Output response
	if includeResp {
		fmt.Printf("HTTP/1.1 %d\n", resp.StatusCode)
		for key, values := range resp.Headers {
			for _, v := range values {
				fmt.Printf("%s: %s\n", key, v)
			}
		}
		fmt.Println()
	}

	return writeResponse(os.Stdout, resp, profile, responseOptions{
		Endpoint: endpoint,
		Silent:   silent,
		MCP:      cmdutil.IsMCPMode(),
		Pretty:   term.IsTerminal(int(os.Stdout.Fd())),
	})
}

// responseOptions holds the per-call output settings of writeResponse.
type responseOptions struct {
	Endpoint string // request path, used for the MCP download redirect
	Silent   bool   // -s/--silent
	MCP      bool   // cmdutil.IsMCPMode()
	Pretty   bool   // stdout is a terminal: indent passthrough JSON
}

// writeResponse writes resp's body to w following the profile's output flags and
// returns the Backlog API error when the status is 400 or higher.
func writeResponse(w io.Writer, resp *httpResponse, profile *config.ResolvedProfile, opts responseOptions) error {
	if resp.StatusCode >= 400 {
		if !opts.Silent && len(resp.Body) > 0 {
			writePassthrough(w, resp.Body, opts.Pretty)
		}
		return internalapi.CheckResponse(&http.Response{
			StatusCode: resp.StatusCode,
			Body:       io.NopCloser(bytes.NewReader(resp.Body)),
		})
	}

	if opts.Silent || len(resp.Body) == 0 {
		return nil
	}

	var jsonData interface{}
	isJSON := json.Unmarshal(resp.Body, &jsonData) == nil

	if !isJSON && opts.MCP {
		apiPath := strings.TrimPrefix(opts.Endpoint, "/api/v2")
		filename := "download"
		if cd := resp.Headers["Content-Disposition"]; len(cd) > 0 {
			if i := strings.Index(cd[0], "filename="); i >= 0 {
				filename = strings.Trim(cd[0][i+9:], "\" ")
			}
		}
		meta := cmdutil.DownloadRedirect{
			Download: true,
			APIPath:  apiPath,
			Filename: filename,
		}
		// outputrule:allow json-encode MCP __download redirect protocol message, not command output
		return json.NewEncoder(w).Encode(meta)
	}

	if isJSON && (profile.Output == "json" || profile.JQ != "" || profile.Template != "") {
		return cmdutil.OutputJSONFromProfile(jsonData, profile.JSONFields, profile.JQ, profile.Template)
	}

	writePassthrough(w, resp.Body, opts.Pretty)
	return nil
}

// writePassthrough writes body unfiltered: JSON re-encoded (2-space indent when pretty,
// compact otherwise, trailing newline), anything else raw followed by "\n".
func writePassthrough(w io.Writer, body []byte, pretty bool) {
	var jsonData interface{}
	if json.Unmarshal(body, &jsonData) == nil {
		// outputrule:allow json-encode raw API passthrough of the response body
		enc := json.NewEncoder(w)
		if pretty {
			enc.SetIndent("", "  ")
		}
		_ = enc.Encode(jsonData)
		return
	}
	_, _ = w.Write(body)
	_, _ = fmt.Fprintln(w)
}

type httpResponse struct {
	StatusCode int
	Headers    map[string][]string
	Body       []byte
}

// rawRequester is the subset of *internalapi.Client used to send API requests.
type rawRequester interface {
	RawRequest(ctx context.Context, method, path string, query url.Values, body io.Reader, contentType string) (*http.Response, error)
}

// doRequest sends the request for the resolved method. GET sends fields as query parameters;
// POST, PUT and PATCH send the --input body as JSON when given, otherwise form fields.
func doRequest(ctx context.Context, client rawRequester, method, endpoint string, query, form url.Values, body io.Reader) (*httpResponse, error) {
	switch method {
	case "GET":
		return doRawRequest(ctx, client, method, endpoint, query, nil, "")
	case "POST", "PUT", "PATCH":
		if body != nil {
			return doJSONRequest(ctx, client, method, endpoint, body)
		}
		return doRawRequest(ctx, client, method, endpoint, nil, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	case "DELETE":
		return doRawRequest(ctx, client, method, endpoint, nil, nil, "")
	default:
		return nil, fmt.Errorf("unsupported HTTP method: %s", method)
	}
}

func doRawRequest(ctx context.Context, client rawRequester, method, path string, query url.Values, body io.Reader, contentType string) (*httpResponse, error) {
	resp, err := client.RawRequest(ctx, method, path, query, body, contentType)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return &httpResponse{
		StatusCode: resp.StatusCode,
		Headers:    resp.Header,
		Body:       respBody,
	}, nil
}

func doJSONRequest(ctx context.Context, client rawRequester, method, path string, body io.Reader) (*httpResponse, error) {
	// Read the body content
	bodyBytes, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}

	// Parse JSON to ensure it's valid
	var jsonData interface{}
	if err := json.Unmarshal(bodyBytes, &jsonData); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}

	return doRawRequest(ctx, client, method, path, nil, bytes.NewReader(bodyBytes), "application/json")
}

var binaryEndpointPatterns = []*regexp.Regexp{
	regexp.MustCompile(`/issues/[^/]+/attachments/\d+$`),
	regexp.MustCompile(`/wikis/\d+/attachments/\d+$`),
	regexp.MustCompile(`/documents/[^/]+/attachments/\d+$`),
	regexp.MustCompile(`/projects/[^/]+/files/\d+$`),
	regexp.MustCompile(`/projects/[^/]+/git/repositories/[^/]+/pullRequests/\d+/attachments/\d+$`),
	regexp.MustCompile(`/space/image$`),
	regexp.MustCompile(`/projects/[^/]+/image$`),
	regexp.MustCompile(`/users/\d+/icon$`),
	regexp.MustCompile(`/teams/\d+/icon$`),
}

func isBinaryEndpoint(path string) bool {
	normalized := strings.TrimPrefix(path, "/api/v2")
	for _, re := range binaryEndpointPatterns {
		if re.MatchString(normalized) {
			return true
		}
	}
	return false
}

func filenameFromPath(apiPath string) string {
	parts := strings.Split(strings.TrimRight(apiPath, "/"), "/")
	if len(parts) >= 2 {
		parent := parts[len(parts)-2]
		if parent == "image" || parent == "icon" {
			return parent + ".png"
		}
	}
	return "download"
}

// resolveTypedValue applies gh-compatible type conversion for -F/--field values.
// @file reads from file, @- reads from stdin, booleans and integers pass through as-is.
func resolveTypedValue(value string) (string, error) {
	if strings.HasPrefix(value, "@") {
		path := value[1:]
		var r io.Reader
		if path == "-" {
			r = os.Stdin
		} else {
			f, err := os.Open(path)
			if err != nil {
				return "", fmt.Errorf("failed to open %s: %w", path, err)
			}
			defer func() { _ = f.Close() }()
			r = f
		}
		data, err := io.ReadAll(r)
		if err != nil {
			return "", fmt.Errorf("failed to read %s: %w", path, err)
		}
		return strings.TrimRight(string(data), "\r\n"), nil
	}

	if value == "true" || value == "false" || value == "null" {
		return value, nil
	}
	if _, err := strconv.Atoi(value); err == nil {
		return value, nil
	}
	return value, nil
}
