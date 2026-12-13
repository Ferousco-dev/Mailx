package docs

import (
	"bytes"
	"encoding/json"
	"html/template"
	"sort"
	"strings"
)

// The public API reference shows only what developers call with an API key:
// operations that carry a tag (Emails, Domains, Webhooks, ...). Untagged
// operations are the web app's own (sign-in, workspaces, people, billing,
// CLI login) and stay out of the served spec and the /docs page. The full
// hand-written spec (OpenAPISpec) is still what the contract tests check.
//
// The servers list is the relative "/v1", so "where to send requests" is
// always the host serving these docs, never a hard-coded domain.

// publicSpec returns the augmented spec trimmed to the developer surface.
func publicSpec(augmented []byte) map[string]any {
	var doc map[string]any
	if err := json.Unmarshal(augmented, &doc); err != nil {
		panic("api: augmented OpenAPI does not parse: " + err.Error())
	}
	paths := doc["paths"].(map[string]any)
	for path, itemAny := range paths {
		item := itemAny.(map[string]any)
		for method, opAny := range item {
			op, ok := opAny.(map[string]any)
			if !ok {
				continue
			}
			if tags, _ := op["tags"].([]any); len(tags) == 0 {
				delete(item, method)
			}
		}
		if len(item) == 0 {
			delete(paths, path)
		}
	}
	doc["info"] = map[string]any{
		"title":       "MailX API",
		"version":     "v1",
		"description": "Send email and follow what happens to it. Every request needs an API key as a Bearer token. Create keys in the dashboard or with `mailx login`.",
		"license":     map[string]any{"name": "MIT", "url": "https://github.com/Ferousco-dev/Mailx/blob/main/LICENSE"},
	}
	doc["servers"] = []any{map[string]any{"url": "/v1", "description": "This MailX server"}}
	doc["security"] = []any{map[string]any{"ApiKeyAuth": []any{}}}
	comps := doc["components"].(map[string]any)
	comps["securitySchemes"] = map[string]any{"ApiKeyAuth": map[string]any{
		"type":        "http",
		"scheme":      "bearer",
		"description": "A MailX API key, like mx_<key_id>_<secret>. Send it as `Authorization: Bearer <key>`.",
	}}
	pruneComponents(doc)
	return doc
}

// pruneComponents drops schemas and responses nothing public refers to, so
// the dashboard's own types don't leak into the developer reference.
func pruneComponents(doc map[string]any) {
	comps := doc["components"].(map[string]any)
	keep := map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			if ref, ok := t["$ref"].(string); ok && !keep[ref] {
				keep[ref] = true
				walk(lookup(doc, ref))
			}
			for _, c := range t {
				walk(c)
			}
		case []any:
			for _, c := range t {
				walk(c)
			}
		}
	}
	walk(doc["paths"])
	for _, kind := range []string{"schemas", "responses", "parameters"} {
		group, ok := comps[kind].(map[string]any)
		if !ok {
			continue
		}
		for name := range group {
			if !keep["#/components/"+kind+"/"+name] {
				delete(group, name)
			}
		}
	}
}

func lookup(doc map[string]any, ref string) any {
	var cur any = doc
	for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[part]
	}
	return cur
}

// ---- The /docs page: plain HTML from the public spec. No scripts and
// nothing loaded from other sites, so it is safe on the API's own domain
// and any reader, people or AI tools, gets the whole reference. ----

type field struct {
	Name, Type, Description string
	Required                bool
}

type opView struct {
	Method, Path, Summary, Description, Anchor string
	Params, Body                               []field
	Responses                                  []field
	Curl                                       string
}

type tagView struct {
	Name, Description, Anchor string
	Ops                       []opView
}

func refName(ref string) string { return ref[strings.LastIndex(ref, "/")+1:] }

func typeOf(s map[string]any) string {
	if ref, ok := s["$ref"].(string); ok {
		return refName(ref)
	}
	t, _ := s["type"].(string)
	if t == "array" {
		if items, ok := s["items"].(map[string]any); ok {
			return typeOf(items) + "[]"
		}
	}
	if enum, ok := s["enum"].([]any); ok && len(enum) > 0 {
		vals := make([]string, 0, len(enum))
		for _, e := range enum {
			if b, err := json.Marshal(e); err == nil {
				vals = append(vals, string(b))
			}
		}
		return strings.Join(vals, " | ")
	}
	if f, ok := s["format"].(string); ok && t != "" {
		return t + " (" + f + ")"
	}
	if t == "" {
		return "object"
	}
	return t
}

// resolve follows one $ref to the schema it names.
func resolve(doc map[string]any, s map[string]any) map[string]any {
	if ref, ok := s["$ref"].(string); ok {
		if m, ok := lookup(doc, ref).(map[string]any); ok {
			return m
		}
	}
	return s
}

func fieldsOf(doc map[string]any, schema map[string]any) []field {
	s := resolve(doc, schema)
	props, _ := s["properties"].(map[string]any)
	req := map[string]bool{}
	if r, ok := s["required"].([]any); ok {
		for _, n := range r {
			if name, ok := n.(string); ok {
				req[name] = true
			}
		}
	}
	names := make([]string, 0, len(props))
	for n := range props {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if req[names[i]] != req[names[j]] {
			return req[names[i]]
		}
		return names[i] < names[j]
	})
	out := make([]field, 0, len(names))
	for _, n := range names {
		p, _ := props[n].(map[string]any)
		desc, _ := p["description"].(string)
		out = append(out, field{Name: n, Type: typeOf(p), Description: desc, Required: req[n]})
	}
	return out
}

// example builds a small request body from a schema's own examples, or
// placeholders, using the required fields (all fields if none are required).
func example(doc map[string]any, schema map[string]any) string {
	s := resolve(doc, schema)
	if ex, ok := s["example"]; ok {
		b, _ := json.MarshalIndent(ex, "", "  ")
		return string(b)
	}
	fields := fieldsOf(doc, schema)
	var pick []field
	for _, f := range fields {
		if f.Required {
			pick = append(pick, f)
		}
	}
	if len(pick) == 0 {
		pick = fields
	}
	props, _ := s["properties"].(map[string]any)
	out := map[string]any{}
	for _, f := range pick {
		p, _ := props[f.Name].(map[string]any)
		switch {
		case p["example"] != nil:
			out[f.Name] = p["example"]
		case p["enum"] != nil && len(p["enum"].([]any)) > 0:
			out[f.Name] = p["enum"].([]any)[0]
		default:
			switch p["type"] {
			case "integer", "number":
				out[f.Name] = 0
			case "boolean":
				out[f.Name] = false
			case "array":
				out[f.Name] = []any{"..."}
			case "object":
				out[f.Name] = map[string]any{}
			default:
				out[f.Name] = "..."
			}
		}
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	return string(b)
}

func buildReference(doc map[string]any) []tagView {
	var order []string
	descs := map[string]string{}
	if tags, ok := doc["tags"].([]any); ok {
		for _, tAny := range tags {
			t := tAny.(map[string]any)
			name, _ := t["name"].(string)
			order = append(order, name)
			descs[name], _ = t["description"].(string)
		}
	}
	byTag := map[string][]opView{}
	paths := doc["paths"].(map[string]any)
	pathNames := make([]string, 0, len(paths))
	for p := range paths {
		pathNames = append(pathNames, p)
	}
	sort.Strings(pathNames)
	methodRank := map[string]int{"get": 0, "post": 1, "put": 2, "patch": 3, "delete": 4}
	for _, path := range pathNames {
		item := paths[path].(map[string]any)
		methods := make([]string, 0, len(item))
		for m := range item {
			methods = append(methods, m)
		}
		sort.Slice(methods, func(i, j int) bool { return methodRank[methods[i]] < methodRank[methods[j]] })
		for _, method := range methods {
			op, ok := item[method].(map[string]any)
			if !ok {
				continue
			}
			v := opView{Method: strings.ToUpper(method), Path: path}
			v.Summary, _ = op["summary"].(string)
			v.Description, _ = op["description"].(string)
			v.Anchor = strings.ToLower(method) + strings.NewReplacer("/", "-", "{", "", "}", "").Replace(path)
			params, _ := op["parameters"].([]any)
			for _, pAny := range params {
				p := resolve(doc, pAny.(map[string]any))
				sch, _ := p["schema"].(map[string]any)
				name, _ := p["name"].(string)
				in, _ := p["in"].(string)
				desc, _ := p["description"].(string)
				req, _ := p["required"].(bool)
				typ := "string"
				if sch != nil {
					typ = typeOf(sch)
				}
				v.Params = append(v.Params, field{Name: name, Type: typ + ", " + in, Description: desc, Required: req})
			}
			curl := []string{`curl -X ` + v.Method + ` "$MAILX_API_URL/v1` + path + `"`, `  -H "Authorization: Bearer $MAILX_API_KEY"`}
			if rb, ok := op["requestBody"].(map[string]any); ok {
				if content, ok := rb["content"].(map[string]any); ok {
					if js, ok := content["application/json"].(map[string]any); ok {
						if sch, ok := js["schema"].(map[string]any); ok {
							v.Body = fieldsOf(doc, sch)
							curl = append(curl, `  -H "Content-Type: application/json"`, `  -d '`+example(doc, sch)+`'`)
						}
					}
				}
			}
			v.Curl = strings.Join(curl, " \\\n")
			if resps, ok := op["responses"].(map[string]any); ok {
				codes := make([]string, 0, len(resps))
				for c := range resps {
					codes = append(codes, c)
				}
				sort.Strings(codes)
				for _, c := range codes {
					r := resolve(doc, resps[c].(map[string]any))
					desc, _ := r["description"].(string)
					v.Responses = append(v.Responses, field{Name: c, Description: desc})
				}
			}
			tags, _ := op["tags"].([]any)
			tag, _ := tags[0].(string)
			byTag[tag] = append(byTag[tag], v)
		}
	}
	var out []tagView
	for _, name := range order {
		if ops := byTag[name]; len(ops) > 0 {
			out = append(out, tagView{Name: name, Description: descs[name], Anchor: strings.ToLower(name), Ops: ops})
			delete(byTag, name)
		}
	}
	rest := make([]string, 0, len(byTag))
	for name := range byTag {
		rest = append(rest, name)
	}
	sort.Strings(rest)
	for _, name := range rest {
		out = append(out, tagView{Name: name, Anchor: strings.ToLower(name), Ops: byTag[name]})
	}
	return out
}

var referenceTemplate = template.Must(template.New("ref").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>API reference · MailX</title>
<meta name="description" content="Every MailX API endpoint for sending email, domains, webhooks and more, with request fields and examples.">
<link rel="alternate" type="application/json" href="/openapi.json" title="OpenAPI">
<style>
*{box-sizing:border-box}
html{-webkit-tap-highlight-color:transparent}
::selection{background:rgba(11,11,12,.14)}
:focus:not(:focus-visible){outline:none}
:focus-visible{outline:2px solid #0b0b0c;outline-offset:3px}
body{margin:0;font:15px/1.6 Satoshi,ui-sans-serif,system-ui,-apple-system,"Segoe UI",sans-serif;color:#3d3d40;background:#fff}
a{color:#0b0b0c}
code,pre{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:13px}
.top{position:sticky;top:0;z-index:2;display:flex;align-items:center;gap:16px;height:60px;padding:0 24px;background:#fff;border-bottom:1px solid #ececea}
.top b{color:#0b0b0c;font-size:16px}
.top a{margin-left:auto;font-size:14px}
.wrap{display:grid;grid-template-columns:240px minmax(0,1fr);gap:48px;max-width:1160px;margin:0 auto;padding:32px 24px 80px}
nav{position:sticky;top:84px;align-self:start;max-height:calc(100vh - 100px);overflow:auto;font-size:14px}
nav p{margin:18px 0 4px;font-weight:700;color:#0b0b0c}
nav p:first-child{margin-top:0}
nav a{display:block;padding:3px 0;color:#5c5c60;text-decoration:none}
nav a:hover{color:#0b0b0c}
main{min-width:0;max-width:780px}
h1{margin:0;font-size:40px;line-height:1.1;letter-spacing:-.03em;color:#0b0b0c}
.lead{margin:12px 0 0;font-size:17px}
h2{margin:56px 0 4px;font-size:26px;letter-spacing:-.02em;color:#0b0b0c;scroll-margin-top:80px}
h3{margin:0;font-size:18px;color:#0b0b0c}
.op{margin-top:24px;padding:22px;border-radius:18px;background:#f6f6f4;scroll-margin-top:80px}
.line{display:flex;flex-wrap:wrap;align-items:center;gap:10px;margin-top:8px}
.m{padding:2px 8px;border-radius:6px;background:#0b0b0c;color:#fff;font:700 12px/1.6 ui-monospace,Menlo,monospace}
.m.GET{background:#e6e6e3;color:#0b0b0c}
.desc{margin:12px 0 0;white-space:pre-line}
h4{margin:18px 0 6px;font-size:13px;color:#0b0b0c}
table{width:100%;border-collapse:collapse;font-size:14px}
td{padding:8px 12px 8px 0;border-top:1px solid #e4e4e1;vertical-align:top}
td:first-child{width:34%}
.t{display:block;color:#8a8a8e;font-size:12.5px}
.req{color:#0b0b0c;font-size:12px;font-weight:700}
pre{margin:0;padding:14px 16px;border-radius:12px;background:#0b0b0c;color:#f1f1ef;overflow-x:auto;line-height:1.6}
@media (max-width:860px){.wrap{grid-template-columns:1fr}nav{position:static;max-height:none}}
</style>
</head>
<body>
<header class="top"><b>MailX API reference</b><a href="/openapi.json">OpenAPI file</a></header>
<div class="wrap">
<nav aria-label="Endpoints">
{{range .}}<p><a href="#{{.Anchor}}">{{.Name}}</a></p>{{range .Ops}}<a href="#{{.Anchor}}">{{.Summary}}</a>{{end}}{{end}}
</nav>
<main>
<h1>API reference</h1>
<p class="lead">Send requests to <code>/v1</code> on your MailX server with an API key: <code>Authorization: Bearer mx_...</code>. Create keys in the dashboard. Errors come back as JSON with a <code>code</code> and a <code>message</code>.</p>
{{range .}}
<h2 id="{{.Anchor}}">{{.Name}}</h2>
{{if .Description}}<p>{{.Description}}</p>{{end}}
{{range .Ops}}
<section class="op" id="{{.Anchor}}">
<h3>{{.Summary}}</h3>
<div class="line"><span class="m {{.Method}}">{{.Method}}</span><code>/v1{{.Path}}</code></div>
{{if .Description}}<p class="desc">{{.Description}}</p>{{end}}
{{if .Params}}<h4>Parameters</h4><table>{{range .Params}}<tr><td><code>{{.Name}}</code>{{if .Required}} <span class="req">required</span>{{end}}<span class="t">{{.Type}}</span></td><td>{{.Description}}</td></tr>{{end}}</table>{{end}}
{{if .Body}}<h4>Body</h4><table>{{range .Body}}<tr><td><code>{{.Name}}</code>{{if .Required}} <span class="req">required</span>{{end}}<span class="t">{{.Type}}</span></td><td>{{.Description}}</td></tr>{{end}}</table>{{end}}
<h4>Example</h4><pre><code>{{.Curl}}</code></pre>
{{if .Responses}}<h4>Responses</h4><table>{{range .Responses}}<tr><td><code>{{.Name}}</code></td><td>{{.Description}}</td></tr>{{end}}</table>{{end}}
</section>
{{end}}
{{end}}
</main>
</div>
</body>
</html>`))

func renderReference(doc map[string]any) []byte {
	var buf bytes.Buffer
	if err := referenceTemplate.Execute(&buf, buildReference(doc)); err != nil {
		panic("api: cannot render the API reference: " + err.Error())
	}
	return buf.Bytes()
}
