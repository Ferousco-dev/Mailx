package bimi

import (
	"strings"
	"testing"
)

// TestValidateSVGBlocksActiveVectorsAndDeduplicatesReasons proves M10.
func TestValidateSVGBlocksActiveVectorsAndDeduplicatesReasons(t *testing.T) {
	cases := []struct {
		name   string
		svg    string
		reason string
	}{
		{
			name:   "onload attribute",
			svg:    `<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10" onload="alert(1)"><title>x</title></svg>`,
			reason: SVGReasonScript,
		},
		{
			name:   "handler element",
			svg:    `<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10"><title>x</title><handler/></svg>`,
			reason: SVGReasonScript,
		},
		{
			name:   "listener element",
			svg:    `<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10"><title>x</title><listener/></svg>`,
			reason: SVGReasonScript,
		},
		{
			name:   "animation element",
			svg:    `<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10"><title>x</title><animation/></svg>`,
			reason: SVGReasonScript,
		},
		{
			name:   "anchor element",
			svg:    `<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10"><title>x</title><a href="#ok"></a></svg>`,
			reason: SVGReasonExternalRef,
		},
		{
			name:   "external css url",
			svg:    `<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10"><title>x</title><rect fill="url(https://evil.example/x)"/></svg>`,
			reason: SVGReasonExternalRef,
		},
		{
			name:   "xml-stylesheet PI",
			svg:    `<?xml-stylesheet type="text/css" href="https://evil.example/a.css"?><svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10"><title>x</title></svg>`,
			reason: SVGReasonStyleElement,
		},
		{
			name:   "DOCTYPE directive",
			svg:    `<!DOCTYPE svg><svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10"><title>x</title></svg>`,
			reason: SVGReasonNotXML,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := ValidateSVG([]byte(tc.svg))
			if res.Valid {
				t.Fatalf("expected invalid SVG for %s, got Valid=true", tc.name)
			}
			found := false
			for _, r := range res.Reasons {
				if r == tc.reason {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("reasons = %v, want %q", res.Reasons, tc.reason)
			}
		})
	}

	// Same-document CSS url(#grad) must still be allowed.
	validSVG := `<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10"><title>x</title><rect fill="url(#g)"/></svg>`
	if res := ValidateSVG([]byte(validSVG)); !res.Valid {
		t.Fatalf("valid fragment url(#g) rejected: %+v", res)
	}

	// Deduplication: 20 <script> tags produce only 1 SVGReasonScript entry.
	spam := `<svg xmlns="http://www.w3.org/2000/svg" version="1.2" baseProfile="tiny-ps" viewBox="0 0 10 10"><title>x</title>` +
		strings.Repeat("<script/>", 20) + `</svg>`
	res := ValidateSVG([]byte(spam))
	if len(res.Reasons) != 1 || res.Reasons[0] != SVGReasonScript {
		t.Fatalf("expected 1 deduplicated reason, got %v", res.Reasons)
	}
}
