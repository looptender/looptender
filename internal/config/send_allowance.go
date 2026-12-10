package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"

	filesnapshot "github.com/looptender/looptender/internal/snapshot"

	"gopkg.in/yaml.v3"
)

type SendAllowanceEdit struct {
	cfg      *Config
	identity os.FileInfo
	after    []byte
}

func (c *Config) PrepareSendAllowance(limit int64) (*SendAllowanceEdit, error) {
	bad := errors.New("send allowance configuration cannot be safely edited")
	if limit <= 0 || limit == c.Loop.Limits.MaxSends {
		return nil, bad
	}
	doc, err := c.sourceDoc()
	if err != nil {
		return nil, bad
	}
	identity, err := filesnapshot.Lstat(c.source.path)
	if err != nil || !identity.Mode().IsRegular() {
		return nil, bad
	}
	loop := field(doc.Content[0], "loop")
	if loop == nil || loop.Kind != yaml.MappingNode {
		return nil, bad
	}
	limits := field(loop, "limits")
	if limits == nil {
		limits = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		loop.Content = append(loop.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "limits"}, limits)
	}
	if limits.Kind != yaml.MappingNode {
		return nil, bad
	}
	scalar := field(limits, "max_sends")
	if scalar == nil {
		scalar = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int"}
		limits.Content = append(limits.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "max_sends"}, scalar)
	}
	if scalar.Kind != yaml.ScalarNode || scalar.Tag != "!!int" {
		return nil, bad
	}
	scalar.Value = strconv.FormatInt(limit, 10)
	after, err := yaml.Marshal(doc)
	if err != nil || len(after) > 1<<20 {
		return nil, bad
	}
	return &SendAllowanceEdit{cfg: c, identity: identity, after: after}, nil
}

func (e *SendAllowanceEdit) AfterDigest() string {
	sum := sha256.Sum256(e.after)
	return hex.EncodeToString(sum[:])
}

func (e *SendAllowanceEdit) Commit() error {
	bad := errors.New("send allowance configuration changed or could not be written")
	unchanged := func() bool {
		info, err := filesnapshot.Lstat(e.cfg.source.path)
		return err == nil && info.Mode().IsRegular() && os.SameFile(e.identity, info) && e.cfg.CheckSources() == nil
	}
	if !unchanged() {
		return bad
	}
	f, err := os.CreateTemp(filepath.Dir(e.cfg.source.path), ".send-allowance-*")
	if err != nil {
		return bad
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(e.after); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil || !unchanged() {
		return bad
	}
	if os.Rename(f.Name(), e.cfg.source.path) != nil {
		return bad
	}
	return nil
}
