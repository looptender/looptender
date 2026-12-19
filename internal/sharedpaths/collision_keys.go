package sharedpaths

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxCollisionKeyRules         = 32
	MaxCollisionKeyPatternBytes  = 256
	MaxCollisionKeyTemplateBytes = 128
	MaxCollisionKeyBytes         = 128
	MaxCollisionLaneIDBytes      = 128
)

var collisionRuleNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

type CollisionKeyRule struct {
	Name    string `json:"name" yaml:"name"`
	Pattern string `json:"pattern" yaml:"pattern"`
	Key     string `json:"key,omitempty" yaml:"key,omitempty"`
}

type LanePaths struct {
	LaneID string   `json:"laneId"`
	Paths  []string `json:"paths"`
}

type CollisionLane struct {
	LaneID string   `json:"laneId"`
	Paths  []string `json:"paths"`
}

type Collision struct {
	Rule  string          `json:"rule"`
	Key   string          `json:"key"`
	Lanes []CollisionLane `json:"lanes"`
}

type CollisionReport struct {
	RulesEvaluated int         `json:"rulesEvaluated"`
	CollisionCount int         `json:"collisionCount"`
	Collisions     []Collision `json:"collisions"`
}

type compiledCollisionRule struct {
	name string
	re   *regexp.Regexp
	key  string
}

type collisionKeyID struct {
	rule string
	key  string
}

func ValidateCollisionKeyRules(rules []CollisionKeyRule) error {
	_, err := compileCollisionKeyRules(rules)
	return err
}

func FindCollisions(rules []CollisionKeyRule, lanes []LanePaths) (CollisionReport, error) {
	if len(rules) == 0 {
		return CollisionReport{Collisions: []Collision{}}, nil
	}

	compiled, err := compileCollisionKeyRules(rules)
	if err != nil {
		return CollisionReport{}, err
	}

	normalizedLanes, err := normalizeLanePaths(lanes)
	if err != nil {
		return CollisionReport{}, err
	}

	matches := make(map[collisionKeyID]map[string]map[string]struct{})
	for _, lane := range normalizedLanes {
		for _, rule := range compiled {
			for _, p := range lane.Paths {
				key, ok, err := extractCollisionKey(rule, p)
				if err != nil {
					return CollisionReport{}, err
				}
				if !ok {
					continue
				}
				id := collisionKeyID{rule: rule.name, key: key}
				byLane, exists := matches[id]
				if !exists {
					byLane = make(map[string]map[string]struct{})
					matches[id] = byLane
				}
				pathSet, exists := byLane[lane.LaneID]
				if !exists {
					pathSet = make(map[string]struct{})
					byLane[lane.LaneID] = pathSet
				}
				pathSet[p] = struct{}{}
			}
		}
	}

	collisions := make([]Collision, 0)
	for id, byLane := range matches {
		if len(byLane) < 2 {
			continue
		}
		laneIDs := make([]string, 0, len(byLane))
		for laneID := range byLane {
			laneIDs = append(laneIDs, laneID)
		}
		sort.Strings(laneIDs)

		collisionLanes := make([]CollisionLane, 0, len(laneIDs))
		for _, laneID := range laneIDs {
			pathSet := byLane[laneID]
			matchedPaths := make([]string, 0, len(pathSet))
			for p := range pathSet {
				matchedPaths = append(matchedPaths, p)
			}
			sort.Strings(matchedPaths)
			collisionLanes = append(collisionLanes, CollisionLane{
				LaneID: laneID,
				Paths:  matchedPaths,
			})
		}

		collisions = append(collisions, Collision{
			Rule:  id.rule,
			Key:   id.key,
			Lanes: collisionLanes,
		})
	}

	sort.Slice(collisions, func(i, j int) bool {
		if collisions[i].Rule != collisions[j].Rule {
			return collisions[i].Rule < collisions[j].Rule
		}
		return collisions[i].Key < collisions[j].Key
	})

	return CollisionReport{
		RulesEvaluated: len(compiled),
		CollisionCount: len(collisions),
		Collisions:     collisions,
	}, nil
}

func compileCollisionKeyRules(rules []CollisionKeyRule) ([]compiledCollisionRule, error) {
	if len(rules) > MaxCollisionKeyRules {
		return nil, fmt.Errorf("collision key rules exceed maximum of %d", MaxCollisionKeyRules)
	}
	seen := make(map[string]struct{}, len(rules))
	compiled := make([]compiledCollisionRule, 0, len(rules))
	for i, rule := range rules {
		if rule.Name == "" || hasControlChar(rule.Name) || !collisionRuleNamePattern.MatchString(rule.Name) {
			return nil, fmt.Errorf("collision key rule %d has invalid name %q", i, rule.Name)
		}
		if _, dup := seen[rule.Name]; dup {
			return nil, fmt.Errorf("duplicate collision key rule name %q", rule.Name)
		}
		seen[rule.Name] = struct{}{}

		if rule.Pattern == "" {
			return nil, fmt.Errorf("collision key rule %q has empty pattern", rule.Name)
		}
		if len(rule.Pattern) > MaxCollisionKeyPatternBytes {
			return nil, fmt.Errorf("collision key rule %q pattern exceeds maximum of %d bytes", rule.Name, MaxCollisionKeyPatternBytes)
		}
		if !utf8.ValidString(rule.Pattern) || hasControlChar(rule.Pattern) {
			return nil, fmt.Errorf("collision key rule %q pattern contains invalid characters", rule.Name)
		}
		re, err := regexp.Compile(rule.Pattern)
		if err != nil {
			return nil, fmt.Errorf("collision key rule %q has invalid pattern: %w", rule.Name, err)
		}

		if len(rule.Key) > MaxCollisionKeyTemplateBytes {
			return nil, fmt.Errorf("collision key rule %q key template exceeds maximum of %d bytes", rule.Name, MaxCollisionKeyTemplateBytes)
		}
		if !utf8.ValidString(rule.Key) || hasControlChar(rule.Key) {
			return nil, fmt.Errorf("collision key rule %q key template contains invalid characters", rule.Name)
		}

		compiled = append(compiled, compiledCollisionRule{
			name: rule.Name,
			re:   re,
			key:  rule.Key,
		})
	}
	return compiled, nil
}

func normalizeLanePaths(lanes []LanePaths) ([]LanePaths, error) {
	seenLanes := make(map[string]struct{}, len(lanes))
	out := make([]LanePaths, 0, len(lanes))
	for i, lane := range lanes {
		if lane.LaneID == "" || strings.TrimSpace(lane.LaneID) != lane.LaneID || len(lane.LaneID) > MaxCollisionLaneIDBytes || !utf8.ValidString(lane.LaneID) || hasControlChar(lane.LaneID) {
			return nil, fmt.Errorf("lane %d has invalid lane ID %q", i, lane.LaneID)
		}
		if _, dup := seenLanes[lane.LaneID]; dup {
			return nil, fmt.Errorf("duplicate lane ID %q", lane.LaneID)
		}
		seenLanes[lane.LaneID] = struct{}{}

		if len(lane.Paths) > maxPaths {
			return nil, fmt.Errorf("lane %q exceeds maximum of %d paths", lane.LaneID, maxPaths)
		}

		seenPaths := make(map[string]struct{}, len(lane.Paths))
		uniquePaths := make([]string, 0, len(lane.Paths))
		for _, rawPath := range lane.Paths {
			normalized, err := normalizeCollisionPath(rawPath)
			if err != nil {
				return nil, fmt.Errorf("lane %q has invalid path %q: %w", lane.LaneID, rawPath, err)
			}
			if _, dup := seenPaths[normalized]; dup {
				continue
			}
			seenPaths[normalized] = struct{}{}
			uniquePaths = append(uniquePaths, normalized)
		}
		sort.Strings(uniquePaths)
		out = append(out, LanePaths{
			LaneID: lane.LaneID,
			Paths:  uniquePaths,
		})
	}
	return out, nil
}

func normalizeCollisionPath(raw string) (string, error) {
	if raw == "" || len(raw) > maxPathBytes || !utf8.ValidString(raw) || hasControlChar(raw) {
		return "", fmt.Errorf("invalid path")
	}
	slashed := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(slashed, "/") || hasWindowsDrivePrefix(slashed) {
		return "", fmt.Errorf("path must be relative")
	}
	cleaned := path.Clean(slashed)
	if !validPath(cleaned) {
		return "", fmt.Errorf("path escapes repository root")
	}
	return cleaned, nil
}

func extractCollisionKey(rule compiledCollisionRule, p string) (string, bool, error) {
	loc := rule.re.FindStringSubmatchIndex(p)
	if loc == nil {
		return "", false, nil
	}

	var raw string
	switch {
	case rule.key != "":
		raw = string(rule.re.ExpandString(nil, rule.key, p, loc))
	case rule.re.NumSubexp() >= 1:
		if len(loc) >= 4 && loc[2] >= 0 && loc[3] >= 0 {
			raw = p[loc[2]:loc[3]]
		}
	default:
		raw = p[loc[0]:loc[1]]
	}

	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, nil
	}
	if !utf8.ValidString(trimmed) || hasControlChar(trimmed) {
		return "", false, fmt.Errorf("collision key for rule %q contains control characters", rule.name)
	}
	if len(trimmed) > MaxCollisionKeyBytes {
		return "", false, fmt.Errorf("collision key for rule %q exceeds maximum of %d bytes", rule.name, MaxCollisionKeyBytes)
	}
	return trimmed, true, nil
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func hasWindowsDrivePrefix(s string) bool {
	if len(s) < 2 || s[1] != ':' {
		return false
	}
	c := s[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
