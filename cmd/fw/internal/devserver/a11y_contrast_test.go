package devserver

import (
	"encoding/json"
	"testing"
)

// TestContrastFaultReadsAuditsIssue checks the decoder for a colour-contrast issue
// from Audits.issueAdded. The event is the protocol's shape with the field names
// the decoder reads; the probed Chrome sent no such event (see auditIssues).
func TestContrastFaultReadsAuditsIssue(t *testing.T) {
	ev := json.RawMessage(`{"issue":{"code":"ColorContrastIssue","details":{"colorContrastIssueDetails":{"nodeId":42,"contrastRatio":2.85,"thresholdAA":4.5}}}}`)
	f, ok := contrastFault(ev)
	if !ok || f.node != 42 || f.kind != findingLowContrast || f.via != viaChromeAudits {
		t.Fatalf("contrastFault = %+v, %v; want node 42, low-contrast, chrome-audits", f, ok)
	}
	if f.details["contrastRatio"] != 2.85 || f.details["thresholdAA"] != 4.5 {
		t.Errorf("details = %+v, want the ratio and the AA threshold", f.details)
	}
}

func TestContrastFaultIgnoresOtherIssues(t *testing.T) {
	for name, ev := range map[string]string{
		"form label":    `{"issue":{"code":"GenericIssue","details":{"genericIssueDetails":{"errorType":"FormLabelForMatchesNonExistingIdError","violatingNodeId":7}}}}`,
		"no node":       `{"issue":{"code":"ColorContrastIssue","details":{"colorContrastIssueDetails":{"nodeId":0,"contrastRatio":1,"thresholdAA":4.5}}}}`,
		"not an object": `"oops"`,
	} {
		if f, ok := contrastFault(json.RawMessage(ev)); ok {
			t.Errorf("%s: contrastFault = %+v, want no finding", name, f)
		}
	}
}
