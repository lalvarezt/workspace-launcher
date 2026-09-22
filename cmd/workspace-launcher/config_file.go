package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type fileConfig struct {
	Roots           *[]string `json:"roots"`
	Recency         *string   `json:"recency"`
	FzfStyle        *string   `json:"fzf_style"`
	FileListCommand *string   `json:"file_list_command"`
	ShowLanguage    *bool     `json:"show_language"`
	ShowGit         *bool     `json:"show_git"`
	GitDirty        *bool     `json:"git_dirty"`
	Jobs            *int      `json:"jobs"`
}

func loadConfigFile() (fileConfig, error) {
	path, err := configFilePath()
	if err != nil {
		return fileConfig{}, err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fileConfig{}, nil
		}
		return fileConfig{}, fmt.Errorf("read config file %s: %w", path, err)
	}

	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return fileConfig{}, fmt.Errorf("read config file %s: expected a JSON object", path)
	}

	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	var cfg fileConfig
	if err := decoder.Decode(&cfg); err != nil {
		return fileConfig{}, fmt.Errorf("read config file %s: %w", path, err)
	}

	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fileConfig{}, fmt.Errorf("read config file %s: multiple JSON values", path)
		}
		return fileConfig{}, fmt.Errorf("read config file %s: %w", path, err)
	}

	return cfg, nil
}

func configFilePath() (string, error) {
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(configHome) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find home directory for config: %w", err)
		}
		configHome = filepath.Join(home, ".config")
	}

	return filepath.Join(configHome, appName, "config.json"), nil
}

func applyFileConfig(cfg *config, fileCfg fileConfig, maxJobs int) error {
	if fileCfg.FileListCommand != nil {
		cfg.fileListCommand = *fileCfg.FileListCommand
	}
	if fileCfg.Roots != nil {
		for i, root := range *fileCfg.Roots {
			if strings.TrimSpace(root) == "" {
				return fmt.Errorf("config field roots[%d] cannot be empty", i)
			}
		}
		cfg.roots = append([]string(nil), (*fileCfg.Roots)...)
	}

	if fileCfg.Recency != nil {
		if err := validateRecency(*fileCfg.Recency); err != nil {
			return fmt.Errorf("config field recency: %w", err)
		}
		cfg.recency = *fileCfg.Recency
	}
	if fileCfg.FzfStyle != nil {
		style, err := parseFzfStyle(*fileCfg.FzfStyle)
		if err != nil {
			return fmt.Errorf("config field fzf_style: %w", err)
		}
		cfg.fzfStyle = style
	}
	if fileCfg.ShowLanguage != nil {
		cfg.showLanguage = *fileCfg.ShowLanguage
	}
	if fileCfg.ShowGit != nil {
		cfg.showGit = *fileCfg.ShowGit
	}
	if fileCfg.GitDirty != nil {
		cfg.gitDirty = *fileCfg.GitDirty
	}
	if fileCfg.Jobs != nil {
		if *fileCfg.Jobs < 1 {
			return errors.New("config field jobs must be at least 1")
		}
		cfg.jobs = clampJobs(*fileCfg.Jobs, maxJobs)
	}

	return nil
}

func validateRecency(value string) error {
	switch value {
	case recencyMtime, recencyGit, recencyOpened:
		return nil
	default:
		return fmt.Errorf("invalid recency: %s", value)
	}
}
