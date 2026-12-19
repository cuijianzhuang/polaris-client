package proxy

import (
	"encoding/json"
	"testing"
)

const urBase = `{
  "outbounds": [
    {"type":"selector","tag":"proxy","outbounds":["a"]},
    {"type":"shadowsocks","tag":"a"},
    {"type":"direct","tag":"direct"}
  ],
  "route": {
    "final": "proxy",
    "rules": [
      {"protocol":"dns","action":"hijack-dns"},
      {"domain_suffix":["example.com"],"action":"route","outbound":"direct"}
    ]
  }
}`

func TestApplyUserRules(t *testing.T) {
	rules := []UserRule{
		{Type: "domain-suffix", Value: "corp.internal", Action: "direct"},
		{Type: "domain-suffix", Value: "other.internal", Action: "direct"},
		{Type: "domain", Value: "ads.example.net", Action: "block"},
		{Type: "ip-cidr", Value: "203.0.113.0/24", Action: "proxy"},
		{Type: "bogus", Value: "x", Action: "proxy"},
		{Type: "domain", Value: "", Action: "proxy"},
	}
	out := ApplyUserRules([]byte(urBase), rules, func(string, ...any) {})
	var cfg struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	rs := cfg.Route.Rules
	if len(rs) != 5 { // hijack + 3 built + template rule
		t.Fatalf("want 5 rules, got %d: %v", len(rs), rs)
	}
	if rs[0]["action"] != "hijack-dns" {
		t.Fatalf("preamble moved: %v", rs[0])
	}
	// direct group merged into one rule with both suffixes.
	if rs[1]["outbound"] != "direct" || len(rs[1]["domain_suffix"].([]any)) != 2 {
		t.Fatalf("direct rule wrong: %v", rs[1])
	}
	if rs[2]["action"] != "reject" {
		t.Fatalf("block rule wrong: %v", rs[2])
	}
	if rs[3]["outbound"] != "proxy" || rs[3]["ip_cidr"] == nil {
		t.Fatalf("proxy rule wrong: %v", rs[3])
	}
	if rs[4]["domain_suffix"] == nil {
		t.Fatalf("template rule lost: %v", rs[4])
	}
}

func TestApplyUserRulesSkipsMissingTargets(t *testing.T) {
	// No direct outbound: direct rules skipped, config still valid.
	raw := []byte(`{"outbounds":[{"type":"selector","tag":"sel","outbounds":["a"]},{"type":"vless","tag":"a"}],"route":{"rules":[]}}`)
	out := ApplyUserRules(raw, []UserRule{
		{Type: "domain", Value: "x.com", Action: "direct"},
		{Type: "domain", Value: "y.com", Action: "proxy"},
	}, func(string, ...any) {})
	var cfg struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Route.Rules) != 1 || cfg.Route.Rules[0]["outbound"] != "sel" {
		t.Fatalf("rules wrong: %v", cfg.Route.Rules)
	}
	// No rules at all: input untouched.
	if got := ApplyUserRules(raw, nil, func(string, ...any) {}); string(got) != string(raw) {
		t.Fatal("empty rules changed the config")
	}
}
