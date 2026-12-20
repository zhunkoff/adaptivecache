package adaptivecache

import "testing"

func TestCacheHooksOptionalCallbacks(t *testing.T) {
	get := func() []byte { return nil }
	release := func([]byte) {}
	tests := []struct {
		name        string
		hooks       CacheHooks[[]byte]
		wantGet     bool
		wantRelease bool
	}{
		{"zero value", CacheHooks[[]byte]{}, false, false},
		{"cache getter only", CacheHooks[[]byte]{CacheGet: get}, true, false},
		{"release only", CacheHooks[[]byte]{Release: release}, false, true},
		{"both callbacks", CacheHooks[[]byte]{CacheGet: get, Release: release}, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.hooks.CacheGet != nil; got != tt.wantGet {
				t.Errorf("CacheGet present = %t, want %t", got, tt.wantGet)
			}
			if got := tt.hooks.Release != nil; got != tt.wantRelease {
				t.Errorf("Release present = %t, want %t", got, tt.wantRelease)
			}
		})
	}
}

func TestCacheHooksErrOptionalCallbacks(t *testing.T) {
	get := func() ([]byte, error) { return nil, nil }
	release := func([]byte) {}
	tests := []struct {
		name        string
		hooks       CacheHooksErr[[]byte]
		wantGet     bool
		wantRelease bool
	}{
		{"zero value", CacheHooksErr[[]byte]{}, false, false},
		{"cache getter only", CacheHooksErr[[]byte]{CacheGet: get}, true, false},
		{"release only", CacheHooksErr[[]byte]{Release: release}, false, true},
		{"both callbacks", CacheHooksErr[[]byte]{CacheGet: get, Release: release}, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.hooks.CacheGet != nil; got != tt.wantGet {
				t.Errorf("CacheGet present = %t, want %t", got, tt.wantGet)
			}
			if got := tt.hooks.Release != nil; got != tt.wantRelease {
				t.Errorf("Release present = %t, want %t", got, tt.wantRelease)
			}
		})
	}
}
