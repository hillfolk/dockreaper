package policy

import (
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/hillfolk/dockreaper/app/config"
)

var builtinNetworks = map[string]struct{}{
	"bridge":          {},
	"host":            {},
	"none":            {},
	"ingress":         {},
	"docker_gwbridge": {},
}

// ResourceMeta carries normalized resource attributes evaluated against
// dockreaper's built-in and user-defined protection rules.
type ResourceMeta struct {
	Type   string
	ID     string
	Names  []string
	Image  string
	Labels map[string]string
}

type compiledPattern struct {
	raw   string
	regex *regexp.Regexp
	glob  string
}

func compilePatterns(patterns []string) ([]compiledPattern, error) {
	out := make([]compiledPattern, 0, len(patterns))
	for _, p := range patterns {
		if strings.HasPrefix(p, "re:") {
			expr := strings.TrimPrefix(p, "re:")
			re, err := regexp.Compile(expr)
			if err != nil {
				return nil, fmt.Errorf("compile regex %q: %w", p, err)
			}
			out = append(out, compiledPattern{raw: p, regex: re})
			continue
		}
		if _, err := path.Match(p, "sample"); err != nil {
			return nil, fmt.Errorf("invalid glob %q: %w", p, err)
		}
		out = append(out, compiledPattern{raw: p, glob: p})
	}
	return out, nil
}

func (p compiledPattern) match(val string) bool {
	if val == "" {
		return false
	}
	if p.regex != nil {
		return p.regex.MatchString(val)
	}
	matched, err := path.Match(p.glob, val)
	return err == nil && matched
}

// Evaluator decides whether a Docker resource is protected from cleanup.
type Evaluator struct {
	protectSelf   bool
	selfHostname  string
	keywords      []string
	labels        map[string]string
	namePatterns  []compiledPattern
	imagePatterns []compiledPattern
}

// NewEvaluator creates an Evaluator from ExcludePolicy.
func NewEvaluator(cfg config.ExcludePolicy) (*Evaluator, error) {
	hostname, _ := os.Hostname()
	return NewEvaluatorWithHostname(cfg, hostname)
}

// NewEvaluatorWithHostname creates an Evaluator with an explicit self hostname
// (useful in deterministic unit tests).
func NewEvaluatorWithHostname(cfg config.ExcludePolicy, selfHostname string) (*Evaluator, error) {
	namePats, err := compilePatterns(cfg.NamePatterns)
	if err != nil {
		return nil, err
	}
	imagePats, err := compilePatterns(cfg.ImagePatterns)
	if err != nil {
		return nil, err
	}

	keywords := make([]string, 0, len(cfg.Keywords))
	for _, kw := range cfg.Keywords {
		trimmed := strings.ToLower(strings.TrimSpace(kw))
		if trimmed != "" {
			keywords = append(keywords, trimmed)
		}
	}

	return &Evaluator{
		protectSelf:   cfg.ProtectSelf,
		selfHostname:  strings.ToLower(strings.TrimSpace(selfHostname)),
		keywords:      keywords,
		labels:        cfg.Labels,
		namePatterns:  namePats,
		imagePatterns: imagePats,
	}, nil
}

// CheckExclusion returns true and a human-readable protection reason if meta
// matches any built-in or user-configured exclusion rule.
func (e *Evaluator) CheckExclusion(meta ResourceMeta) (bool, string) {
	if meta.Type == "network" {
		for _, n := range meta.Names {
			if _, ok := builtinNetworks[strings.ToLower(n)]; ok {
				return true, "built-in docker network"
			}
		}
	}

	if e.protectSelf && meta.Type == "container" {
		if e.selfHostname != "" && len(e.selfHostname) >= 6 && strings.HasPrefix(strings.ToLower(meta.ID), e.selfHostname) {
			return true, "self protection (dockreaper)"
		}
		for _, n := range meta.Names {
			if strings.Contains(strings.ToLower(n), "dockreaper") {
				return true, "self protection (dockreaper)"
			}
		}
	}

	for key, expected := range e.labels {
		if actual, ok := meta.Labels[key]; ok {
			if expected == "" || expected == "*" || actual == expected {
				return true, fmt.Sprintf("label %s=%s", key, actual)
			}
		}
	}

	if len(e.keywords) > 0 {
		haystacks := make([]string, 0, len(meta.Names)+3)
		haystacks = append(haystacks, meta.Names...)
		if meta.Image != "" {
			haystacks = append(haystacks, meta.Image)
		}
		if proj := meta.Labels["com.docker.compose.project"]; proj != "" {
			haystacks = append(haystacks, proj)
		}
		if svc := meta.Labels["com.docker.compose.service"]; svc != "" {
			haystacks = append(haystacks, svc)
		}
		for _, kw := range e.keywords {
			for _, h := range haystacks {
				if strings.Contains(strings.ToLower(h), kw) {
					return true, fmt.Sprintf("keyword %q", kw)
				}
			}
		}
	}

	for _, pat := range e.namePatterns {
		for _, n := range meta.Names {
			if pat.match(n) {
				return true, fmt.Sprintf("name pattern %q", pat.raw)
			}
		}
	}

	for _, pat := range e.imagePatterns {
		if meta.Image != "" && pat.match(meta.Image) {
			return true, fmt.Sprintf("image pattern %q", pat.raw)
		}
		if meta.Type == "image" {
			for _, tag := range meta.Names {
				if pat.match(tag) {
					return true, fmt.Sprintf("image pattern %q", pat.raw)
				}
			}
		}
	}

	return false, ""
}
