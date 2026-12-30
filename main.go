package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

const defaultPort = 8080

var VERSION = "dev"

type options struct {
	target  string
	version bool
	debug   bool
	port    int
	rules   headerRules
}

func parseOptions(args []string) (*pflag.FlagSet, options, error) {
	var opts options
	flagSet := pflag.NewFlagSet("reverseproxy", pflag.ContinueOnError)
	flagSet.StringP("target", "t", "", "target backend server URL")
	flagSet.BoolP("version", "v", false, "print version")
	flagSet.Bool("debug", false, "enable debug logging")
	flagSet.IntP("port", "p", defaultPort, "listen port")
	flagSet.Var(headerRuleFlag{kind: ruleKindSet, rules: &opts.rules}, "set-header", "override or add a request header, format HeaderName:HeaderValue (repeatable)")
	flagSet.Var(headerRuleFlag{kind: ruleKindReplace, rules: &opts.rules}, "replace-header", "override an existing request header only, format HeaderName:HeaderValue (repeatable)")
	flagSet.Var(headerRuleFlag{kind: ruleKindAdd, rules: &opts.rules}, "add-header", "add a request header, format HeaderName:HeaderValue (repeatable)")
	flagSet.Var(headerRuleFlag{kind: ruleKindRemove, rules: &opts.rules}, "remove-header", "remove matching request headers, HeaderName supports glob matching (repeatable)")

	if err := flagSet.Parse(args); err != nil {
		return flagSet, options{}, err
	}

	v := viper.New()
	if err := v.BindPFlags(flagSet); err != nil {
		return flagSet, options{}, err
	}
	opts.target = v.GetString("target")
	opts.version = v.GetBool("version")
	opts.debug = v.GetBool("debug")
	opts.port = v.GetInt("port")
	return flagSet, opts, nil
}

func main() {
	flagSet, opts, err := parseOptions(os.Args[1:])
	if err != nil {
		if !errors.Is(err, pflag.ErrHelp) {
			os.Exit(2)
		}
		return
	}

	if opts.version {
		fmt.Printf("version: %s\n", VERSION)
		return
	}

	if opts.debug {
		slog.SetLogLoggerLevel(slog.LevelDebug)
	}

	if opts.target == "" {
		flagSet.Usage()
		slog.Warn("target URL is required")
		os.Exit(-1)
	}

	targetURL, err := url.Parse(opts.target)
	if err != nil {
		slog.Error("invalud target URL", "target", opts.target, "err", err)
		os.Exit(-1)
	}

	slog.Debug("header rules configured",
		"set-header", opts.rules.StringFor(ruleKindSet),
		"replace-header", opts.rules.StringFor(ruleKindReplace),
		"add-header", opts.rules.StringFor(ruleKindAdd),
		"remove-header", opts.rules.StringFor(ruleKindRemove),
	)

	proxy := newReverseProxy(targetURL, opts.rules)

	http.Handle("/", proxy)

	listenAddr := fmt.Sprintf(":%d", opts.port)
	fmt.Printf("Reverse proxy listening on %s, forwarding to %s\n", listenAddr, targetURL.Host)
	err = http.ListenAndServe(listenAddr, nil)
	if err != nil {
		slog.Error("listen failed", "err", err)
		os.Exit(-1)
	}
}

func newReverseProxy(targetURL *url.URL, rules headerRules) *httputil.ReverseProxy {
	proxy := httputil.NewSingleHostReverseProxy(targetURL)
	director := proxy.Director
	proxy.Director = func(req *http.Request) {
		director(req)
		applyHeaderRules(req, rules)
	}
	return proxy
}

type headerRuleKind int

const (
	ruleKindSet headerRuleKind = iota
	ruleKindReplace
	ruleKindAdd
	ruleKindRemove
)

func (k headerRuleKind) String() string {
	switch k {
	case ruleKindSet:
		return "set-header"
	case ruleKindReplace:
		return "replace-header"
	case ruleKindAdd:
		return "add-header"
	case ruleKindRemove:
		return "remove-header"
	default:
		return "unknown"
	}
}

type headerRule struct {
	kind  headerRuleKind
	name  string
	value string
}

// headerRules preserves the order in which flags appear on the command line.
type headerRules []headerRule

func (r *headerRules) add(kind headerRuleKind, raw string) error {
	if kind == ruleKindRemove {
		pattern := strings.TrimSpace(raw)
		if pattern == "" {
			return fmt.Errorf("header pattern is empty")
		}
		// Validate the glob eagerly so malformed patterns fail at startup.
		if _, err := path.Match(strings.ToLower(pattern), ""); err != nil {
			return fmt.Errorf("invalid header pattern %q: %w", raw, err)
		}
		*r = append(*r, headerRule{kind: kind, name: pattern})
		return nil
	}

	name, value, ok := strings.Cut(raw, ":")
	if !ok {
		return fmt.Errorf("invalid header %q: expected HeaderName:HeaderValue", raw)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("invalid header %q: header name is empty", raw)
	}
	*r = append(*r, headerRule{kind: kind, name: name, value: strings.TrimSpace(value)})
	return nil
}

func (r headerRules) StringFor(kind headerRuleKind) string {
	parts := make([]string, 0)
	for _, rule := range r {
		if rule.kind != kind {
			continue
		}
		if kind == ruleKindRemove {
			parts = append(parts, rule.name)
		} else {
			parts = append(parts, rule.name+":"+rule.value)
		}
	}
	return strings.Join(parts, ", ")
}

// headerRuleFlag adapts one flag name to the shared ordered rule list.
type headerRuleFlag struct {
	kind  headerRuleKind
	rules *headerRules
}

func (f headerRuleFlag) String() string {
	if f.rules == nil {
		return ""
	}
	return f.rules.StringFor(f.kind)
}

func (f headerRuleFlag) Set(raw string) error {
	return f.rules.add(f.kind, raw)
}

func (f headerRuleFlag) Type() string {
	return "string"
}

// applyHeaderRules mutates request headers in the order the rules were supplied.
func applyHeaderRules(req *http.Request, rules headerRules) {
	header := req.Header

	for _, rule := range rules {
		switch rule.kind {
		case ruleKindRemove:
			pattern := strings.ToLower(rule.name)
			if matched, _ := path.Match(pattern, "host"); matched {
				// The Host header is carried by Request.Host, not Request.Header.
				req.Host = ""
				delete(header, "Host")
			}
			for name := range header {
				if matched, _ := path.Match(pattern, strings.ToLower(name)); matched {
					delete(header, name)
				}
			}
		case ruleKindReplace:
			if strings.EqualFold(rule.name, "Host") {
				if req.Host != "" {
					req.Host = rule.value
				}
				delete(header, "Host")
				continue
			}
			key := http.CanonicalHeaderKey(rule.name)
			if _, ok := header[key]; ok {
				header.Set(key, rule.value)
			}
		case ruleKindSet:
			if strings.EqualFold(rule.name, "Host") {
				// net/http sends Request.Host as the Host header and ignores
				// Header["Host"], so set it on the request field instead.
				req.Host = rule.value
				delete(header, "Host")
				continue
			}
			header.Set(rule.name, rule.value)
		case ruleKindAdd:
			if strings.EqualFold(rule.name, "Host") {
				// HTTP allows only one Host value, so treat add as an override too.
				req.Host = rule.value
				delete(header, "Host")
				continue
			}
			header.Add(rule.name, rule.value)
		}
	}
}
