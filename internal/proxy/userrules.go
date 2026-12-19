package proxy

import (
	"encoding/json"
	"strings"
)

// UserRule is one local split-routing rule from the client's
// proxy-rules.json: traffic matching Type+Value goes to Action
// ("proxy", "direct" or "block"), ahead of the subscription's own
// route rules (but behind its DNS hijack / sniff preamble).
type UserRule struct {
	Type   string `json:"type"` // domain | domain-suffix | domain-keyword | ip-cidr
	Value  string `json:"value"`
	Action string `json:"action"` // proxy | direct | block
}

var ruleField = map[string]string{
	"domain":         "domain",
	"domain-suffix":  "domain_suffix",
	"domain-keyword": "domain_keyword",
	"ip-cidr":        "ip_cidr",
}

// ApplyUserRules merges local split-routing rules into a prepared
// sing-box config. Rules whose target outbound does not exist in
// the config are skipped (and logged), never producing an invalid
// config. With no applicable rules the input is returned as-is.
func ApplyUserRules(raw []byte, rules []UserRule, logf func(string, ...any)) []byte {
	if len(rules) == 0 {
		return raw
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return raw
	}
	outbounds, _ := cfg["outbounds"].([]any)
	tags := map[string]bool{}
	var directTag, selectorTag string
	for _, ob := range outbounds {
		m, _ := ob.(map[string]any)
		if m == nil {
			continue
		}
		tag, _ := m["tag"].(string)
		typ, _ := m["type"].(string)
		if tag != "" {
			tags[tag] = true
		}
		if typ == "direct" && directTag == "" {
			directTag = tag
		}
		if (typ == "selector" || typ == "urltest") && selectorTag == "" {
			selectorTag = tag
		}
	}
	route, _ := cfg["route"].(map[string]any)
	proxyTag := ""
	if route != nil {
		if f, _ := route["final"].(string); f != "" && tags[f] {
			proxyTag = f
		}
	}
	if proxyTag == "" {
		proxyTag = selectorTag
	}
	if proxyTag == "" && tags["proxy"] {
		proxyTag = "proxy"
	}

	// Group values by (field, action-target), first-seen order.
	type groupKey struct{ field, target string }
	var order []groupKey
	values := map[groupKey][]string{}
	seen := map[groupKey]map[string]bool{}
	add := func(field, target, v string) {
		k := groupKey{field, target}
		if seen[k] == nil {
			seen[k] = map[string]bool{}
			order = append(order, k)
		}
		if !seen[k][v] {
			seen[k][v] = true
			values[k] = append(values[k], v)
		}
	}
	for _, r := range rules {
		field, ok := ruleField[r.Type]
		v := strings.TrimSpace(r.Value)
		if !ok || v == "" {
			continue
		}
		switch r.Action {
		case "block":
			add(field, "", v)
		case "direct":
			if directTag == "" {
				logf("proxy: user rule %s %s skipped: config has no direct outbound", r.Type, v)
				continue
			}
			add(field, "direct:"+directTag, v)
		case "proxy":
			if proxyTag == "" {
				logf("proxy: user rule %s %s skipped: no proxy outbound found", r.Type, v)
				continue
			}
			add(field, "proxy:"+proxyTag, v)
		}
	}
	if len(order) == 0 {
		return raw
	}
	var built []any
	for _, k := range order {
		rule := map[string]any{k.field: values[k]}
		if k.target == "" {
			rule["action"] = "reject"
		} else {
			rule["action"] = "route"
			rule["outbound"] = strings.SplitN(k.target, ":", 2)[1]
		}
		built = append(built, rule)
	}

	if route == nil {
		route = map[string]any{}
		cfg["route"] = route
	}
	existing, _ := route["rules"].([]any)
	// Keep the template's DNS/sniff preamble ahead of user rules:
	// a user domain rule must never shadow the DNS hijack.
	at := 0
	for at < len(existing) {
		m, _ := existing[at].(map[string]any)
		if m == nil {
			break
		}
		action, _ := m["action"].(string)
		proto, _ := m["protocol"].(string)
		if action == "hijack-dns" || action == "sniff" || proto == "dns" {
			at++
			continue
		}
		break
	}
	merged := make([]any, 0, len(existing)+len(built))
	merged = append(merged, existing[:at]...)
	merged = append(merged, built...)
	merged = append(merged, existing[at:]...)
	route["rules"] = merged
	out, err := json.Marshal(cfg)
	if err != nil {
		return raw
	}
	return out
}
