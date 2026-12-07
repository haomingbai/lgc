package configuration

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func resolvePath(invocation arguments.Invocation) (string, error) {
	if invocation.ConfigPathSet {
		if strings.TrimSpace(invocation.ConfigPath) == "" {
			return "", usageError("configuration path must not be empty")
		}
		return invocation.ConfigPath, nil
	}
	return DefaultPath()
}

// loadFile reads and strictly decodes one configuration file. A missing
// default file is reported as an absent value; a missing explicit file is an
// error.
func loadFile(path string, explicit bool, catalog ProviderCatalog) (File, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && !explicit {
			return File{}, false, nil
		}
		return File{}, false, domain.Wrap(
			domain.ErrUsage,
			fmt.Sprintf("read configuration %s", path),
			err,
		)
	}

	file := DefaultFile(catalog)
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return File{}, false, domain.Wrap(
			domain.ErrUsage,
			fmt.Sprintf("parse configuration %s", path),
			err,
		)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return File{}, false, domain.Wrap(
			domain.ErrUsage,
			fmt.Sprintf("parse configuration %s", path),
			errors.New("unexpected trailing data"),
		)
	}
	mergeDefaultProviderConfigs(data, &file, catalog)
	return file, true, nil
}

// writeDefaultFile silently persists the default configuration when the
// default configuration file does not yet exist.
func writeDefaultFile(path string, file File) error {
	content, err := Encode(file)
	if err != nil {
		return domain.Wrap(domain.ErrUsage, "encode default configuration", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return domain.Wrap(domain.ErrUsage, "create configuration directory", err)
	}
	fileHandle, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			if _, statErr := os.Stat(path); statErr == nil {
				return nil
			}
		}
		return domain.Wrap(domain.ErrUsage, "write default configuration", err)
	}
	if _, err := fileHandle.Write(content); err != nil {
		_ = fileHandle.Close()
		_ = os.Remove(path)
		return domain.Wrap(domain.ErrUsage, "write default configuration", err)
	}
	if err := fileHandle.Close(); err != nil {
		return domain.Wrap(domain.ErrUsage, "write default configuration", err)
	}
	return nil
}

// mergeDefaultProviderConfigs merges each explicitly supplied provider
// configuration object over its built-in defaults. Encoding/json replaces a
// whole map value when the document supplies one, so a partial provider
// document would otherwise discard the defaults for its omitted fields.
func mergeDefaultProviderConfigs(data []byte, file *File, catalog ProviderCatalog) {
	var document struct {
		PluginConfig map[string]json.RawMessage `json:"plugin_config"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return
	}
	defaults := DefaultFile(catalog).PluginConfig
	for providerID, raw := range document.PluginConfig {
		value := strings.TrimSpace(string(raw))
		if value == "" || value == "null" {
			if file.PluginConfig == nil {
				file.PluginConfig = make(map[string]port.ProviderConfig)
			}
			file.PluginConfig[providerID] = nil
			continue
		}
		var overrides map[string]json.RawMessage
		if err := json.Unmarshal(raw, &overrides); err != nil {
			continue
		}
		merged := make(port.ProviderConfig, len(defaults[providerID])+len(overrides))
		for key, defaultValue := range defaults[providerID] {
			merged[key] = defaultValue
		}
		for key, override := range overrides {
			merged[key] = override
		}
		if file.PluginConfig == nil {
			file.PluginConfig = make(map[string]port.ProviderConfig)
		}
		file.PluginConfig[providerID] = merged
	}
}
