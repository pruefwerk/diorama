package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"gopkg.in/yaml.v3"
)

func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(b))
	decoder.KnownFields(true)
	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		return nil, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	} else if err == nil {
		return nil, fmt.Errorf("multiple scenario documents are not supported")
	}
	return &cfg, nil
}

func LoadPlan(path string) (*Plan, Diagnostics) {
	cfg, err := Load(path)
	if err != nil {
		return nil, Diagnostics{diag("scenario", CodeInvalidValue, err.Error())}
	}
	if diagnostics := Validate(cfg); diagnostics.HasErrors() {
		return nil, diagnostics
	}
	normalized, diagnostics := Normalize(cfg)
	if diagnostics.HasErrors() {
		return nil, diagnostics
	}
	return Compile(normalized)
}
