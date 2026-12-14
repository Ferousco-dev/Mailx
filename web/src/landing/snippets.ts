// The same send request in the languages developers use most. Each one uses
// only what ships with the language, so nobody needs an SDK to start.
// web/src/landing/snippets.test.ts checks they all send the same email.

export type Snippet = { id: string; label: string; code: string };

export const SNIPPETS: Snippet[] = [
  {
    id: "curl",
    label: "cURL",
    code: `curl "$MAILX_API_URL/v1/emails" \\
  -H "Authorization: Bearer $MAILX_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "from": "hi@yourapp.com",
    "to": ["ada@example.com"],
    "subject": "Your sign-in code",
    "text": "482913"
  }'`,
  },
  {
    id: "node",
    label: "Node.js",
    code: `const res = await fetch(\`\${process.env.MAILX_API_URL}/v1/emails\`, {
  method: "POST",
  headers: {
    Authorization: \`Bearer \${process.env.MAILX_API_KEY}\`,
    "Content-Type": "application/json",
  },
  body: JSON.stringify({
    from: "hi@yourapp.com",
    to: ["ada@example.com"],
    subject: "Your sign-in code",
    text: "482913",
  }),
});

console.log(res.status, await res.json());`,
  },
  {
    id: "python",
    label: "Python",
    code: `import json, os, urllib.request

body = json.dumps({
    "from": "hi@yourapp.com",
    "to": ["ada@example.com"],
    "subject": "Your sign-in code",
    "text": "482913",
}).encode()

req = urllib.request.Request(
    os.environ["MAILX_API_URL"] + "/v1/emails",
    data=body,
    headers={
        "Authorization": "Bearer " + os.environ["MAILX_API_KEY"],
        "Content-Type": "application/json",
    },
)

with urllib.request.urlopen(req) as res:
    print(res.status, json.load(res))`,
  },
  {
    id: "go",
    label: "Go",
    code: `package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
)

func main() {
	body, _ := json.Marshal(map[string]any{
		"from":    "hi@yourapp.com",
		"to":      []string{"ada@example.com"},
		"subject": "Your sign-in code",
		"text":    "482913",
	})

	req, _ := http.NewRequest("POST", os.Getenv("MAILX_API_URL")+"/v1/emails", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+os.Getenv("MAILX_API_KEY"))
	req.Header.Set("Content-Type", "application/json")

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		panic(err)
	}
	defer res.Body.Close()
	fmt.Println(res.Status)
}`,
  },
  {
    id: "php",
    label: "PHP",
    code: `<?php
$ch = curl_init(getenv('MAILX_API_URL') . '/v1/emails');
curl_setopt_array($ch, [
    CURLOPT_POST => true,
    CURLOPT_RETURNTRANSFER => true,
    CURLOPT_HTTPHEADER => [
        'Authorization: Bearer ' . getenv('MAILX_API_KEY'),
        'Content-Type: application/json',
    ],
    CURLOPT_POSTFIELDS => json_encode([
        'from' => 'hi@yourapp.com',
        'to' => ['ada@example.com'],
        'subject' => 'Your sign-in code',
        'text' => '482913',
    ]),
]);

$res = curl_exec($ch);
echo curl_getinfo($ch, CURLINFO_HTTP_CODE), ' ', $res, PHP_EOL;`,
  },
  {
    id: "ruby",
    label: "Ruby",
    code: `require "net/http"
require "json"

uri = URI("#{ENV["MAILX_API_URL"]}/v1/emails")
req = Net::HTTP::Post.new(uri,
  "Authorization" => "Bearer #{ENV["MAILX_API_KEY"]}",
  "Content-Type" => "application/json")
req.body = {
  from: "hi@yourapp.com",
  to: ["ada@example.com"],
  subject: "Your sign-in code",
  text: "482913"
}.to_json

res = Net::HTTP.start(uri.host, uri.port, use_ssl: uri.scheme == "https") do |http|
  http.request(req)
end
puts res.code, res.body`,
  },
  {
    id: "java",
    label: "Java",
    code: `import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;

public class Send {
    public static void main(String[] args) throws Exception {
        String json = """
            {"from": "hi@yourapp.com", "to": ["ada@example.com"],
             "subject": "Your sign-in code", "text": "482913"}""";

        HttpRequest req = HttpRequest.newBuilder()
            .uri(URI.create(System.getenv("MAILX_API_URL") + "/v1/emails"))
            .header("Authorization", "Bearer " + System.getenv("MAILX_API_KEY"))
            .header("Content-Type", "application/json")
            .POST(HttpRequest.BodyPublishers.ofString(json))
            .build();

        HttpResponse<String> res = HttpClient.newHttpClient()
            .send(req, HttpResponse.BodyHandlers.ofString());
        System.out.println(res.statusCode() + " " + res.body());
    }
}`,
  },
  {
    id: "csharp",
    label: "C#",
    code: `using System.Net.Http.Headers;
using System.Net.Http.Json;

var http = new HttpClient();
http.DefaultRequestHeaders.Authorization = new AuthenticationHeaderValue(
    "Bearer", Environment.GetEnvironmentVariable("MAILX_API_KEY"));

var res = await http.PostAsJsonAsync(
    Environment.GetEnvironmentVariable("MAILX_API_URL") + "/v1/emails",
    new
    {
        @from = "hi@yourapp.com",
        to = new[] { "ada@example.com" },
        subject = "Your sign-in code",
        text = "482913",
    });

Console.WriteLine($"{(int)res.StatusCode} {await res.Content.ReadAsStringAsync()}");`,
  },
];
