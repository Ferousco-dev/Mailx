package bimi

import (
	"encoding/xml"
	"io"
	"strconv"
	"strings"
)

// MaxLogoBytes is the BIMI Group's published SVG Tiny P/S size ceiling.
const MaxLogoBytes = 32 * 1024

// SVGResult reports what MailX's structural check found. This is NOT a
// certification of full SVG Tiny 1.2 Portable/Secure conformance — MailX
// checks the security-relevant subset (no scripts, no external references,
// no raster/style embedding, required root attributes, a title, a square
// viewBox, the size bound) that it can verify safely and truthfully. A
// provider's own renderer is the actual authority on full-profile
// conformance.
type SVGResult struct {
	Valid      bool
	Reasons    []string // bounded codes, never raw markup
	HasTitle   bool
	SquareView bool
}

// SVG validation reason codes.
const (
	SVGReasonTooLarge       = "logo_too_large"
	SVGReasonNotXML         = "not_well_formed_xml"
	SVGReasonNotSVGRoot     = "root_element_not_svg"
	SVGReasonBadVersion     = "missing_or_wrong_version"
	SVGReasonBadProfile     = "missing_or_wrong_base_profile"
	SVGReasonMissingViewBox = "missing_viewbox"
	SVGReasonNotSquare      = "viewbox_not_square"
	SVGReasonMissingTitle   = "missing_title_element"
	SVGReasonScript         = "contains_script_element"
	SVGReasonForeignObject  = "contains_foreignobject_element"
	SVGReasonRasterImage    = "contains_raster_image_element"
	SVGReasonStyleElement   = "contains_style_element"
	SVGReasonExternalRef    = "contains_external_reference"
	SVGReasonTooDeep        = "document_too_deeply_nested"
	SVGReasonTooManyNodes   = "document_too_many_elements"
)

const (
	maxSVGDepth = 64
	maxSVGNodes = 20000
)

// bannedElements cannot appear anywhere in a BIMI SVG: each is either a
// script/animation vector or an embedded-raster/external-CSS mechanism the
// Portable/Secure profile forbids (keys are lowercased; matched case-insensitively).
var bannedElements = map[string]string{
	"script":           SVGReasonScript,
	"foreignobject":    SVGReasonForeignObject,
	"image":            SVGReasonRasterImage,
	"style":            SVGReasonStyleElement,
	"animate":          SVGReasonScript,
	"animatetransform": SVGReasonScript,
	"animatemotion":    SVGReasonScript,
	"set":              SVGReasonScript,
	"handler":          SVGReasonScript,
	"listener":         SVGReasonScript,
	"animation":        SVGReasonScript,
	"a":                SVGReasonExternalRef,
}

func addReason(res *SVGResult, seen map[string]bool, reason string) {
	if seen[reason] {
		return
	}
	seen[reason] = true
	res.Reasons = append(res.Reasons, reason)
}

// ValidateSVG performs a bounded, safe structural check of a candidate BIMI
// logo. It never executes scripts, never resolves external entities or
// references (Go's encoding/xml does not fetch DTDs/entities), and stops
// reading well before an oversized or deeply-nested document could exhaust
// memory.
func ValidateSVG(data []byte) SVGResult {
	var res SVGResult
	seen := make(map[string]bool)
	if len(data) > MaxLogoBytes {
		addReason(&res, seen, SVGReasonTooLarge)
		return res
	}
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	dec.Strict = true
	dec.Entity = map[string]string{} // no entity expansion at all

	depth := 0
	nodes := 0
	sawRoot := false
	rootOK := true

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			addReason(&res, seen, SVGReasonNotXML)
			return res
		}
		switch t := tok.(type) {
		case xml.ProcInst:
			if strings.EqualFold(t.Target, "xml-stylesheet") {
				addReason(&res, seen, SVGReasonStyleElement)
			}
		case xml.Directive:
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(string(t))), "DOCTYPE") {
				addReason(&res, seen, SVGReasonNotXML)
			}
		case xml.StartElement:
			nodes++
			depth++
			if nodes > maxSVGNodes {
				addReason(&res, seen, SVGReasonTooManyNodes)
				return res
			}
			if depth > maxSVGDepth {
				addReason(&res, seen, SVGReasonTooDeep)
				return res
			}
			local := t.Name.Local
			if !sawRoot {
				sawRoot = true
				if local != "svg" {
					addReason(&res, seen, SVGReasonNotSVGRoot)
					rootOK = false
				} else {
					checkRootAttrs(t, &res, seen)
				}
			}
			if reason, banned := bannedElements[strings.ToLower(local)]; banned {
				addReason(&res, seen, reason)
			}
			if local == "title" {
				res.HasTitle = true
			}
			if hasEventAttr(t) {
				addReason(&res, seen, SVGReasonScript)
			}
			if hasExternalRef(t) {
				addReason(&res, seen, SVGReasonExternalRef)
			}
		case xml.EndElement:
			depth--
		}
	}
	if !sawRoot || !rootOK {
		if !sawRoot {
			addReason(&res, seen, SVGReasonNotXML)
		}
		return res
	}
	if !res.HasTitle {
		addReason(&res, seen, SVGReasonMissingTitle)
	}
	res.Valid = len(res.Reasons) == 0
	return res
}

func checkRootAttrs(t xml.StartElement, res *SVGResult, seen map[string]bool) {
	var version, profile, viewBox string
	for _, a := range t.Attr {
		switch a.Name.Local {
		case "version":
			version = a.Value
		case "baseProfile":
			profile = a.Value
		case "viewBox":
			viewBox = a.Value
		}
	}
	if version != "1.2" {
		addReason(res, seen, SVGReasonBadVersion)
	}
	if profile != "tiny-ps" {
		addReason(res, seen, SVGReasonBadProfile)
	}
	if viewBox == "" {
		addReason(res, seen, SVGReasonMissingViewBox)
		return
	}
	w, h, ok := parseViewBoxWH(viewBox)
	if !ok || w != h {
		addReason(res, seen, SVGReasonNotSquare)
		return
	}
	res.SquareView = true
}

func parseViewBoxWH(v string) (w, h float64, ok bool) {
	fields := strings.Fields(v)
	if len(fields) != 4 {
		return 0, 0, false
	}
	w, err1 := strconv.ParseFloat(fields[2], 64)
	h, err2 := strconv.ParseFloat(fields[3], 64)
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

// hasEventAttr reports whether t carries any inline event-handler attribute
// (onload, onclick, onerror, etc.) forbidden by SVG Tiny P/S (Audit M10).
func hasEventAttr(t xml.StartElement) bool {
	for _, a := range t.Attr {
		name := strings.ToLower(a.Name.Local)
		if len(name) > 2 && strings.HasPrefix(name, "on") {
			return true
		}
	}
	return false
}

// hasExternalRef reports whether t carries an href/xlink:href attribute or a
// CSS url(...) reference pointing somewhere other than a same-document fragment
// ("#..."), the only reference form the Portable/Secure profile allows.
func hasExternalRef(t xml.StartElement) bool {
	for _, a := range t.Attr {
		if strings.EqualFold(a.Name.Local, "href") {
			v := strings.TrimSpace(a.Value)
			if v != "" && !strings.HasPrefix(v, "#") {
				return true
			}
		}
		if hasExternalCSSURL(a.Value) {
			return true
		}
	}
	return false
}

func hasExternalCSSURL(val string) bool {
	lower := strings.ToLower(val)
	for {
		idx := strings.Index(lower, "url(")
		if idx < 0 {
			return false
		}
		rest := lower[idx+4:]
		end := strings.IndexByte(rest, ')')
		target := rest
		if end >= 0 {
			target = rest[:end]
		}
		target = strings.TrimSpace(target)
		target = strings.Trim(target, `"'`)
		target = strings.TrimSpace(target)
		if !strings.HasPrefix(target, "#") {
			return true
		}
		if end < 0 {
			return false
		}
		lower = rest[end+1:]
	}
}
