package configuration

import (
	"encoding/json"

	"github.com/haomingbai/lgc/lib/port"
	captchamultimodal "github.com/haomingbai/lgc/plugin/captcha/multimodal"
	problemhttp "github.com/haomingbai/lgc/plugin/problem/http"
	sessionfile "github.com/haomingbai/lgc/plugin/sessionstore/file"
)

func defaultPluginConfigs() map[string]port.ProviderConfig {
	stringValue := func(value string) json.RawMessage {
		encoded, _ := json.Marshal(value)
		return encoded
	}
	intValue := func(value int) json.RawMessage {
		encoded, _ := json.Marshal(value)
		return encoded
	}
	return map[string]port.ProviderConfig{
		captchamultimodal.ProviderID: {
			"endpoint":              stringValue("https://api.deepseek.com/chat/completions"),
			"model":                 stringValue("deepseek-flash"),
			"api_key_ref":           stringValue("env:LGC_CAPTCHA_API_KEY"),
			"timeout":               stringValue("60s"),
			"max_response_bytes":    intValue(65536),
			"max_answer_bytes":      intValue(256),
			"max_output_tokens":     intValue(128),
			"max_transport_retries": intValue(1),
			"disable_thinking":      json.RawMessage("true"),
		},
		sessionfile.ProviderID: {
			"root": stringValue(""),
		},
		problemhttp.ProviderID: {
			"max_response_bytes": intValue(defaultMaxResponseBytes),
		},
	}
}

func cloneFile(file File) File {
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
