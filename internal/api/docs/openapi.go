package docs

import (
	_ "embed"
	"encoding/json"
	"net/http"
)

// OpenAPISpec is hand-written (contract-first), not generated from Go
// types/routes. Rationale (see the v0.18 report's "OpenAPI architecture"
// section): the public JSON schema is a deliberate product surface with
// its own naming/shape decisions (e.g. "html"/"text", not Go field
// names), and MailX still has a small route surface — a generator would
// buy safety against drift at the cost of a dependency this milestone
// does not otherwise need. openapi_test.go keeps it from silently
// diverging from the real handlers by asserting the documented routes
// and schemas match runtime behavior.
// The spec itself lives in openapi.json next to this file and is compiled
// into the binary, so editing it needs no Go changes.
//
//go:embed openapi.json
var OpenAPISpec string

// openAPIServed is openAPISpec plus the v0.31 rate-limit contract, added
// programmatically so EVERY operation documents 429 and every mutating operation
// documents 503 with Retry-After: a hand-edited spec could forget one. Built once at
// start; a spec that cannot be augmented is a programming error.
var openAPIServed = mustAugmentOpenAPI(OpenAPISpec)

const abuseControlsDescription = " Abuse controls: requests are limited per account (a tenant limit that every API key of the account shares, plus a smaller per-key guard), and sending is limited by deliverable recipients (suppressed recipients are not counted), by undelivered messages per account (429 tenant_queue_full) and by system-wide backlog (503 system_busy). A refusal never stores anything and never consumes an Idempotency-Key: retry the same key after Retry-After. Idempotent replays are not charged. 429 means the account exceeded a limit; 503 means MailX is at capacity or its limiter is unavailable (sending fails closed). Both carry Retry-After in whole seconds."

func mustAugmentOpenAPI(raw string) []byte {
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		panic("api: openAPISpec does not parse: " + err.Error())
	}
	retryHeader := map[string]any{"Retry-After": map[string]any{
		"description": "Seconds to wait before retrying the same request (RFC 9110 10.2.3). Exact for rate limits; a fixed short interval for capacity refusals.",
		"schema":      map[string]any{"type": "integer", "minimum": 1},
	}}
	comps := doc["components"].(map[string]any)
	resps := comps["responses"].(map[string]any)
	resps["RateLimited"] = map[string]any{
		"description": "Too Many Requests: the account or API key exceeded a limit (codes tenant_rate_limited, api_key_rate_limited, recipient_rate_limited, tenant_queue_full). Nothing was stored and no Idempotency-Key was consumed.",
		"headers":     retryHeader,
		"content":     map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/APIError"}}},
	}
	resps["Unavailable"] = map[string]any{
		"description": "Service Unavailable: MailX is at capacity (system_busy) or a dependency needed to enforce limits or sign mail is unavailable (rate_limiter_unavailable, dkim_signing_unavailable, authentication_unavailable). Nothing was stored.",
		"headers":     retryHeader,
		"content":     map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/APIError"}}},
	}
	for _, pathItem := range doc["paths"].(map[string]any) {
		for method, opAny := range pathItem.(map[string]any) {
			op, ok := opAny.(map[string]any)
			if !ok {
				continue
			}
			r := op["responses"].(map[string]any)
			r["429"] = map[string]any{"$ref": "#/components/responses/RateLimited"}
			if method == "post" || method == "put" || method == "patch" || method == "delete" {
				r["503"] = map[string]any{"$ref": "#/components/responses/Unavailable"}
			}
		}
	}
	send := doc["paths"].(map[string]any)["/emails"].(map[string]any)["post"].(map[string]any)
	send["description"] = send["description"].(string) + abuseControlsDescription
	out, err := json.Marshal(doc)
	if err != nil {
		panic("api: cannot encode OpenAPI: " + err.Error())
	}
	return out
}

func ServeOpenAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(openAPIServed)
}

// serveDocs renders Swagger UI (from a CDN, development-only) against
// /openapi.json so `docker compose up` gives an interactive contract with
// no build step. Config flags (deepLinking, persistAuthorization, tag
// sorting) are the same defaults most public API docs ship with, not
// MailX-specific choices.
const docsPage = `<!DOCTYPE html>
<html>
<head>
  <meta charset="utf-8">
  <title>MailX API Reference</title>
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <link rel="icon" href="data:,">
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css">
  <style>
    body { margin: 0; }
    .topbar { display: none; }
  </style>
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.onload = () => SwaggerUIBundle({
      url: '/openapi.json',
      dom_id: '#swagger-ui',
      deepLinking: true,
      persistAuthorization: true,
      docExpansion: 'list',
      tagsSorter: 'alpha',
      operationsSorter: 'alpha',
      filter: true,
      displayRequestDuration: true
    });
  </script>
</body>
</html>`

func ServeDocs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html")
	_, _ = w.Write([]byte(docsPage))
}
