package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
)

func TestParseOptionsDefaults(t *testing.T) {
	_, opts, err := parseOptions(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.port != defaultPort {
		t.Fatalf("port = %d, want %d", opts.port, defaultPort)
	}
	if opts.target != "" || opts.version || opts.debug || len(opts.rules) != 0 {
		t.Fatalf("unexpected defaults: %#v", opts)
	}
}

func TestParseOptions(t *testing.T) {
	_, opts, err := parseOptions([]string{
		"-t", "http://127.0.0.1:8888",
		"-p", "9090",
		"--debug",
		"--set-header", "X-Set:1",
		"--add-header", "X-Add:2",
		"--remove-header", "X-Debug-*",
		"--replace-header", "X-Replace:3",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if opts.target != "http://127.0.0.1:8888" {
		t.Fatalf("target = %q", opts.target)
	}
	if opts.port != 9090 || !opts.debug || opts.version {
		t.Fatalf("unexpected scalar options: %#v", opts)
	}
	want := headerRules{
		{kind: ruleKindSet, name: "X-Set", value: "1"},
		{kind: ruleKindAdd, name: "X-Add", value: "2"},
		{kind: ruleKindRemove, name: "X-Debug-*"},
		{kind: ruleKindReplace, name: "X-Replace", value: "3"},
	}
	if !reflect.DeepEqual(opts.rules, want) {
		t.Fatalf("rules = %#v, want %#v", opts.rules, want)
	}
}

type headerRuleSpec struct {
	kind headerRuleKind
	raw  string
}

func mustHeaderRules(t *testing.T, specs ...headerRuleSpec) headerRules {
	t.Helper()
	var rules headerRules
	for _, spec := range specs {
		if err := rules.add(spec.kind, spec.raw); err != nil {
			t.Fatalf("add(%v, %q) unexpected error: %v", spec.kind, spec.raw, err)
		}
	}
	return rules
}

func TestHeaderRulesAdd(t *testing.T) {
	rules := mustHeaderRules(t,
		headerRuleSpec{ruleKindSet, "X-Test: value"},
		headerRuleSpec{ruleKindAdd, "X-Colon: a:b:c"},
		headerRuleSpec{ruleKindRemove, " X-Debug-* "},
	)
	want := headerRules{
		{kind: ruleKindSet, name: "X-Test", value: "value"},
		{kind: ruleKindAdd, name: "X-Colon", value: "a:b:c"},
		{kind: ruleKindRemove, name: "X-Debug-*"},
	}
	if !reflect.DeepEqual(rules, want) {
		t.Fatalf("got %#v, want %#v", rules, want)
	}
}

func TestHeaderRulesAddInvalid(t *testing.T) {
	for _, kind := range []headerRuleKind{ruleKindSet, ruleKindReplace, ruleKindAdd} {
		for _, raw := range []string{"missing-colon", ":value", "  : value"} {
			var rules headerRules
			if err := rules.add(kind, raw); err == nil {
				t.Errorf("add(%v, %q) expected error", kind, raw)
			}
		}
	}
	for _, raw := range []string{"", "X-["} {
		var rules headerRules
		if err := rules.add(ruleKindRemove, raw); err == nil {
			t.Errorf("add(remove, %q) expected error", raw)
		}
	}
}

func TestHeaderRulesStringFor(t *testing.T) {
	rules := mustHeaderRules(t,
		headerRuleSpec{ruleKindSet, "X-Set:1"},
		headerRuleSpec{ruleKindRemove, "X-Debug-*"},
		headerRuleSpec{ruleKindAdd, "X-Add:2"},
		headerRuleSpec{ruleKindSet, "X-Set2:3"},
	)
	if got := rules.StringFor(ruleKindSet); got != "X-Set:1, X-Set2:3" {
		t.Fatalf("set = %q", got)
	}
	if got := rules.StringFor(ruleKindAdd); got != "X-Add:2" {
		t.Fatalf("add = %q", got)
	}
	if got := rules.StringFor(ruleKindRemove); got != "X-Debug-*" {
		t.Fatalf("remove = %q", got)
	}
	if got := rules.StringFor(ruleKindReplace); got != "" {
		t.Fatalf("replace = %q, want empty", got)
	}
}

func TestApplyHeaderRules(t *testing.T) {
	tests := []struct {
		name   string
		header http.Header
		rules  headerRules
		want   http.Header
	}{
		{
			name: "set overrides existing and adds new",
			header: http.Header{
				"X-Existing": {"old"},
			},
			rules: mustHeaderRules(t,
				headerRuleSpec{ruleKindSet, "X-Existing:new"},
				headerRuleSpec{ruleKindSet, "X-New:value"},
			),
			want: http.Header{
				"X-Existing": {"new"},
				"X-New":      {"value"},
			},
		},
		{
			name: "replace only changes existing headers",
			header: http.Header{
				"X-Existing": {"old"},
			},
			rules: mustHeaderRules(t,
				headerRuleSpec{ruleKindReplace, "X-Existing:new"},
				headerRuleSpec{ruleKindReplace, "X-Absent:ignored"},
			),
			want: http.Header{
				"X-Existing": {"new"},
			},
		},
		{
			name: "add appends values",
			header: http.Header{
				"X-Existing": {"one"},
			},
			rules: mustHeaderRules(t,
				headerRuleSpec{ruleKindAdd, "X-Existing:two"},
				headerRuleSpec{ruleKindAdd, "X-New:three"},
			),
			want: http.Header{
				"X-Existing": {"one", "two"},
				"X-New":      {"three"},
			},
		},
		{
			name: "remove supports case-insensitive glob",
			header: http.Header{
				"X-Debug-A": {"1"},
				"X-Debug-B": {"2"},
				"X-Keep":    {"3"},
			},
			rules: mustHeaderRules(t,
				headerRuleSpec{ruleKindRemove, "x-debug-*"},
			),
			want: http.Header{
				"X-Keep": {"3"},
			},
		},
		{
			name: "rules run in supplied order",
			header: http.Header{
				"X-Order": {"initial"},
			},
			rules: mustHeaderRules(t,
				headerRuleSpec{ruleKindAdd, "X-Order:added"},
				headerRuleSpec{ruleKindRemove, "X-Order"},
				headerRuleSpec{ruleKindSet, "X-Order:set"},
				headerRuleSpec{ruleKindAdd, "X-Order:final"},
			),
			want: http.Header{
				"X-Order": {"set", "final"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &http.Request{Header: tt.header}
			applyHeaderRules(req, tt.rules)
			if !reflect.DeepEqual(req.Header, tt.want) {
				t.Fatalf("got %#v, want %#v", req.Header, tt.want)
			}
		})
	}
}

func TestApplyHeaderRulesHost(t *testing.T) {
	req := &http.Request{
		Host:   "original.example",
		Header: http.Header{},
	}
	applyHeaderRules(req, mustHeaderRules(t,
		headerRuleSpec{ruleKindSet, "Host:dsh.pve-debian.isayme.top"},
	))
	if req.Host != "dsh.pve-debian.isayme.top" {
		t.Fatalf("Host = %q, want %q", req.Host, "dsh.pve-debian.isayme.top")
	}
	if _, ok := req.Header["Host"]; ok {
		t.Fatalf("Header[Host] should not be set: %#v", req.Header)
	}
}

func TestProxyHeaderRulesIntegration(t *testing.T) {
	var gotHost string
	var gotHeader http.Header
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		gotHeader = r.Header.Clone()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()

	targetURL, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	rules := mustHeaderRules(t,
		headerRuleSpec{ruleKindSet, "Host:dsh.pve-debian.isayme.top"},
		headerRuleSpec{ruleKindSet, "X-Override:new"},
		headerRuleSpec{ruleKindReplace, "X-Replace:replaced"},
		headerRuleSpec{ruleKindReplace, "X-Absent:should-not-exist"},
		headerRuleSpec{ruleKindAdd, "X-Add:added"},
		headerRuleSpec{ruleKindAdd, "X-Order:added"},
		headerRuleSpec{ruleKindRemove, "X-Order"},
		headerRuleSpec{ruleKindRemove, "X-Remove-*"},
	)
	proxy := httptest.NewServer(newReverseProxy(targetURL, rules))
	defer proxy.Close()

	req, err := http.NewRequest(http.MethodGet, proxy.URL+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Override", "old")
	req.Header.Set("X-Replace", "old")
	req.Header.Set("X-Remove-Me", "remove")
	req.Header.Set("X-Keep", "keep")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}

	if gotHost != "dsh.pve-debian.isayme.top" {
		t.Fatalf("backend Host = %q, want %q", gotHost, "dsh.pve-debian.isayme.top")
	}
	if gotHeader.Get("X-Override") != "new" {
		t.Fatalf("X-Override = %q, want %q", gotHeader.Get("X-Override"), "new")
	}
	if gotHeader.Get("X-Replace") != "replaced" {
		t.Fatalf("X-Replace = %q, want %q", gotHeader.Get("X-Replace"), "replaced")
	}
	if gotHeader.Get("X-Absent") != "" {
		t.Fatalf("X-Absent = %q, want absent", gotHeader.Get("X-Absent"))
	}
	if gotHeader.Get("X-Add") != "added" {
		t.Fatalf("X-Add = %q, want %q", gotHeader.Get("X-Add"), "added")
	}
	if gotHeader.Get("X-Order") != "" {
		t.Fatalf("X-Order = %q, want removed after add", gotHeader.Get("X-Order"))
	}
	if gotHeader.Get("X-Remove-Me") != "" {
		t.Fatalf("X-Remove-Me = %q, want removed", gotHeader.Get("X-Remove-Me"))
	}
	if gotHeader.Get("X-Keep") != "keep" {
		t.Fatalf("X-Keep = %q, want %q", gotHeader.Get("X-Keep"), "keep")
	}
}
