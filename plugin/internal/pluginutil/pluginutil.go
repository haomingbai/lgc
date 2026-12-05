// Package pluginutil provides internal helpers shared by bundled plugins.
package pluginutil

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/haomingbai/lgc/lib/port"
)

// ContextError returns ctx.Err() when ctx is non-nil, or nil otherwise.
func ContextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

// ContextCause returns the parent context error when present, otherwise the
// derived run context error.
func ContextCause(parent, run context.Context) error {
	if parent != nil && parent.Err() != nil {
		return parent.Err()
	}
	if run == nil {
		return nil
	}
	return run.Err()
}

// Duration decodes a JSON duration string such as "20s" or "60s".
type Duration struct {
	time.Duration
}

// UnmarshalJSON parses a JSON string into a time.Duration value.
func (d *Duration) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return errors.New(`duration must be a string such as "60s"`)
	}
	parsed, err := time.ParseDuration(text)
	if err != nil {
		return fmt.Errorf("invalid duration: %w", err)
	}
	d.Duration = parsed
	return nil
}

// DecodeStrict decodes providerConfig into target while rejecting unknown
// fields. An empty providerConfig leaves target untouched.
func DecodeStrict(providerConfig port.ProviderConfig, target any) error {
	if len(providerConfig) == 0 {
		return nil
	}
	raw, err := json.Marshal(providerConfig)
	if err != nil {
		return fmt.Errorf("encode provider configuration: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode provider configuration: %w", err)
	}
	return nil
}

// MarshalRaw encodes a static default configuration value as json.RawMessage.
// It panics if value cannot be marshaled because default configs are constant.
func MarshalRaw(value any) json.RawMessage {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("pluginutil: marshal default config value: %v", err))
	}
	return encoded
}
