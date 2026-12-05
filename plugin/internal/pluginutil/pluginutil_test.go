package pluginutil

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/port"
)

func TestContextError(t *testing.T) {
	if err := ContextError(nil); err != nil {
		t.Fatalf("ContextError(nil) = %v, want nil", err)
	}
	if err := ContextError(context.Background()); err != nil {
		t.Fatalf("ContextError(background) = %v, want nil", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ContextError(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("ContextError(canceled) = %v, want context.Canceled", err)
	}
}

func TestContextCause(t *testing.T) {
	parentCanceled, parentCancel := context.WithCancel(context.Background())
	parentCancel()
	runTimeout, runCancel := context.WithTimeout(context.Background(), time.Hour)
	defer runCancel()

	if err := ContextCause(parentCanceled, runTimeout); !errors.Is(err, context.Canceled) {
		t.Fatalf("ContextCause(parent canceled) = %v, want context.Canceled", err)
	}
	if err := ContextCause(context.Background(), parentCanceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("ContextCause(run canceled) = %v, want context.Canceled", err)
	}
	if err := ContextCause(nil, nil); err != nil {
		t.Fatalf("ContextCause(nil, nil) = %v, want nil", err)
	}
	if err := ContextCause(nil, parentCanceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("ContextCause(nil, run canceled) = %v, want context.Canceled", err)
	}
}

func TestDurationUnmarshalJSON(t *testing.T) {
	var parsed Duration
	if err := json.Unmarshal([]byte(`"15s"`), &parsed); err != nil {
		t.Fatalf("Unmarshal(15s): %v", err)
	}
	if parsed.Duration != 15*time.Second {
		t.Fatalf("Duration = %v, want 15s", parsed.Duration)
	}

	if err := json.Unmarshal([]byte(`15`), &parsed); err == nil ||
		!strings.Contains(err.Error(), "duration must be a string") {
		t.Fatalf("Unmarshal(15) error = %v, want string diagnostic", err)
	}

	if err := json.Unmarshal([]byte(`"soon"`), &parsed); err == nil ||
		!strings.Contains(err.Error(), "invalid duration") {
		t.Fatalf("Unmarshal(soon) error = %v, want invalid duration diagnostic", err)
	}
}

func TestDecodeStrict(t *testing.T) {
	type sampleConfig struct {
		Name    string    `json:"name"`
		Timeout *Duration `json:"timeout"`
	}

	var empty sampleConfig
	if err := DecodeStrict(nil, &empty); err != nil {
		t.Fatalf("DecodeStrict(nil): %v", err)
	}
	if empty.Name != "" || empty.Timeout != nil {
		t.Fatalf("DecodeStrict(nil) mutated target: %+v", empty)
	}

	var decoded sampleConfig
	err := DecodeStrict(port.ProviderConfig{
		"name":    MarshalRaw("ok"),
		"timeout": MarshalRaw("3s"),
	}, &decoded)
	if err != nil {
		t.Fatalf("DecodeStrict(valid): %v", err)
	}
	if decoded.Name != "ok" || decoded.Timeout == nil || decoded.Timeout.Duration != 3*time.Second {
		t.Fatalf("decoded = %+v", decoded)
	}

	var unknown sampleConfig
	err = DecodeStrict(port.ProviderConfig{
		"extra": MarshalRaw(true),
	}, &unknown)
	if err == nil || !strings.Contains(err.Error(), "decode provider configuration") {
		t.Fatalf("DecodeStrict(unknown) error = %v, want decode diagnostic", err)
	}

	var invalidRaw sampleConfig
	err = DecodeStrict(port.ProviderConfig{
		"name": json.RawMessage("not-json"),
	}, &invalidRaw)
	if err == nil || !strings.Contains(err.Error(), "encode provider configuration") {
		t.Fatalf("DecodeStrict(invalid raw) error = %v, want encode diagnostic", err)
	}
}

func TestMarshalRaw(t *testing.T) {
	if got := string(MarshalRaw("hello")); got != `"hello"` {
		t.Fatalf("MarshalRaw(string) = %s", got)
	}
	if got := string(MarshalRaw(42)); got != `42` {
		t.Fatalf("MarshalRaw(int) = %s", got)
	}
	if got := string(MarshalRaw(true)); got != `true` {
		t.Fatalf("MarshalRaw(bool) = %s", got)
	}

	defer func() {
		if recovered := recover(); recovered == nil {
			t.Fatal("MarshalRaw(func) did not panic")
		}
	}()
	_ = MarshalRaw(func() {})
}
