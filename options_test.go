package adaptivecache

import (
	"testing"
	"time"
)

func TestOptionsValidateValid(t *testing.T) {
	tests := []struct {
		name         string
		opts         Options
		wantEnableAt int
	}{
		{"zero value", Options{}, 1},
		{"explicit first call", Options{EnableAt: 1}, 1},
		{"window without frequency restrictions", Options{Window: time.Second}, 1},
		{"activation threshold", Options{EnableAt: 2, Window: time.Second}, 2},
		{"deactivation with default activation", Options{DisableBelow: 1, Window: time.Second}, 1},
		{"equal explicit thresholds", Options{EnableAt: 2, DisableBelow: 2, Window: time.Second}, 2},
		{"separate thresholds", Options{EnableAt: 3, DisableBelow: 2, Window: time.Nanosecond}, 3},
		{"TTL only", Options{TTL: time.Second}, 1},
		{"idle expiration only", Options{IdleTimeout: time.Second}, 1},
		{"both expirations", Options{TTL: time.Second, IdleTimeout: 2 * time.Second}, 1},
		{"fallback without retry delay", Options{FallbackOnCacheGetError: true}, 1},
		{"fallback with retry delay", Options{FallbackOnCacheGetError: true, CacheGetRetryDelay: time.Nanosecond}, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := tt.opts
			if err := opts.Validate(); err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if opts != tt.opts {
				t.Errorf("Validate() changed options: got %+v, want %+v", opts, tt.opts)
			}
			if got := opts.effectiveEnableAt(); got != tt.wantEnableAt {
				t.Errorf("effectiveEnableAt() = %d, want %d", got, tt.wantEnableAt)
			}
		})
	}
}

func TestOptionsValidateInvalid(t *testing.T) {
	tests := []struct {
		name string
		opts Options
	}{
		{"negative window", Options{Window: -time.Nanosecond}},
		{"negative activation threshold", Options{EnableAt: -1}},
		{"negative deactivation threshold", Options{DisableBelow: -1}},
		{"negative TTL", Options{TTL: -time.Nanosecond}},
		{"negative idle timeout", Options{IdleTimeout: -time.Nanosecond}},
		{"negative retry delay", Options{FallbackOnCacheGetError: true, CacheGetRetryDelay: -time.Nanosecond}},
		{"deactivation above default activation", Options{DisableBelow: 2, Window: time.Second}},
		{"deactivation above explicit activation", Options{EnableAt: 2, DisableBelow: 3, Window: time.Second}},
		{"activation without window", Options{EnableAt: 2}},
		{"deactivation without window", Options{DisableBelow: 1}},
		{"both thresholds without window", Options{EnableAt: 2, DisableBelow: 2}},
		{"retry delay without fallback", Options{CacheGetRetryDelay: time.Nanosecond}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := tt.opts
			if err := opts.Validate(); err == nil {
				t.Error("Validate() = nil, want an error")
			}
			if opts != tt.opts {
				t.Errorf("Validate() changed options: got %+v, want %+v", opts, tt.opts)
			}
		})
	}
}
