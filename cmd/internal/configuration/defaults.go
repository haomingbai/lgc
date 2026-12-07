package configuration

import (
	"encoding/json"

	"github.com/haomingbai/lgc/lib/port"
)

func cloneFile(file File) File {
	file.CaptchaProviders = append([]string(nil), file.CaptchaProviders...)
	file.PluginConfig = cloneProviderConfigs(file.PluginConfig)
	return file
}

func cloneProviderConfigs(
	source map[string]port.ProviderConfig,
) map[string]port.ProviderConfig {
	if source == nil {
		return nil
	}
	cloned := make(map[string]port.ProviderConfig, len(source))
	for providerID, providerConfig := range source {
		if providerConfig == nil {
			cloned[providerID] = nil
			continue
		}
		copied := make(port.ProviderConfig, len(providerConfig))
		for key, value := range providerConfig {
			copied[key] = append(json.RawMessage(nil), value...)
		}
		cloned[providerID] = copied
	}
	return cloned
}
