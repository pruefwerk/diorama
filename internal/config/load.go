package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

var ErrConfigPathRequired = errors.New("DIORAMA_CONFIG_DIR or config file path is required")
var ErrConfigFileNotFound = errors.New("config file not found")
var ErrMultipleConfigDocuments = errors.New("multiple config documents are not supported")
var ErrUnsupportedConfigFormat = errors.New("unsupported config file format")

func LoadFromEnv() (Config, error) {
	cfg, _, err := LoadFromEnvWithRoot()
	return cfg, err
}

func LoadFromEnvWithRoot() (Config, string, error) {
	path := os.Getenv("DIORAMA_CONFIG_DIR")
	if path == "" {
		path = "./configs"
	}
	return LoadWithRoot(path)
}

func Load(path string) (Config, error) {
	cfg, _, err := LoadWithRoot(path)
	return cfg, err
}

func LoadWithRoot(path string) (Config, string, error) {
	if path == "" {
		return Config{}, "", ErrConfigPathRequired
	}

	info, err := os.Stat(path)
	if err != nil {
		return Config{}, "", err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return Config{}, "", err
	}
	if info.IsDir() {
		for _, name := range []string{"mvp.yaml", "mvp.yml", "config.yaml", "config.yml", "mvp.json", "config.json"} {
			cfg, err := loadFile(filepath.Join(abs, name))
			if err == nil {
				return cfg, abs, nil
			}
			if !errors.Is(err, os.ErrNotExist) {
				return Config{}, "", err
			}
		}
		return Config{}, "", fmt.Errorf("%w: no mvp.yaml, config.yaml, mvp.json, or config.json in %s", ErrConfigFileNotFound, path)
	}
	cfg, err := loadFile(abs)
	if err != nil {
		return Config{}, "", err
	}
	return cfg, filepath.Dir(abs), nil
}

func loadFile(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yaml", ".yml":
		decoder := yaml.NewDecoder(bytes.NewReader(b))
		decoder.KnownFields(true)
		if err = decoder.Decode(&cfg); err == nil {
			var extra any
			if extraErr := decoder.Decode(&extra); extraErr != nil && !errors.Is(extraErr, io.EOF) {
				err = extraErr
			} else if extraErr == nil {
				err = ErrMultipleConfigDocuments
			}
		}
	case ".json":
		decoder := json.NewDecoder(bytes.NewReader(b))
		decoder.DisallowUnknownFields()
		if err = decoder.Decode(&cfg); err == nil {
			var extra any
			if extraErr := decoder.Decode(&extra); extraErr != nil && !errors.Is(extraErr, io.EOF) {
				err = extraErr
			} else if extraErr == nil {
				err = ErrMultipleConfigDocuments
			}
		}
	default:
		return Config{}, fmt.Errorf("%w: %s", ErrUnsupportedConfigFormat, path)
	}
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}
