package notification

import (
	"strings"
	"testing"
)

func TestFormatReasonLabels(t *testing.T) {
	tests := []struct {
		reason int
		want   string
	}{
		{3, "Issue added"},
		{4, "Issue updated"},
		{14, "Document commented"},
		{17, "Document mention"},
		{99, "Notification"},
		{7, "Notification"},
		{0, "Notification"},
	}
	for _, tt := range tests {
		if got := formatReason(tt.reason); !strings.Contains(got, tt.want) {
			t.Errorf("formatReason(%d) = %q, want to contain %q", tt.reason, got, tt.want)
		}
	}

	if got := formatReason(3); strings.Contains(got, "Updated") {
		t.Errorf("formatReason(3) = %q, must not contain Updated", got)
	}
	if got := formatReason(4); strings.Contains(got, "Mentioned") {
		t.Errorf("formatReason(4) = %q, must not contain Mentioned", got)
	}
}
