package cmdutil

import (
	"fmt"
	"io"

	"github.com/pkg/browser"
	"github.com/yacchi/backlog-cli/packages/backlog/internal/config"
)

// openBrowser is a variable so tests can replace the browser launcher.
var openBrowser = browser.OpenURL

// OpenWebURL handles a --web flag for url.
//
// Outside MCP mode it opens url in the browser and writes nothing to w.
// In MCP mode it never launches a browser: when the profile requests JSON
// output (json, jq or template) it writes the URL as JSON to w, otherwise it
// writes the URL followed by a newline.
func OpenWebURL(w io.Writer, profile *config.ResolvedProfile, url string) error {
	if !IsMCPMode() {
		return openBrowser(url)
	}
	if profile != nil && (profile.Output == "json" || profile.JQ != "" || profile.Template != "") {
		return OutputJSONFromProfileTo(w, map[string]string{"url": url}, profile)
	}
	_, err := fmt.Fprintln(w, url)
	return err
}
