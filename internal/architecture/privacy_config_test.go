package architecture

import (
	"encoding/json"
	"reflect"
	"testing"

	"wingsh/internal/privacyconfig"
	"wingsh/internal/redact"
	"wingsh/internal/store"
)

func TestPrivacyConfigurationWireCompatibility(t *testing.T) {
	if reflect.TypeFor[redact.Config]() != reflect.TypeFor[privacyconfig.Config]() || reflect.TypeFor[redact.AllowTerm]() != reflect.TypeFor[privacyconfig.AllowTerm]() {
		t.Fatal("engine and persistence configuration diverged")
	}
	// Persistence and the engine share the flattened privacy configuration payload.
	const wire = `{"mode":"rules","redact_secrets":true,"redact_network":true,"redact_pii":false,"model_score":0.8,"alias_ttl_hours":12,"hide_host_meta":true,"custom_terms":["fixture"],"allow_terms":[{"value":"public.internal","category":"network","host_id":"a"}],"revision":9,"scope":"selected","host_ids":["a"]}`
	var saved store.AppPrivacy
	if err := json.Unmarshal([]byte(wire), &saved); err != nil {
		t.Fatal(err)
	}
	engine := redact.New(saved.Config, nil)
	if !engine.Config.Enabled() || engine.Config.CustomTerms[0] != "fixture" || engine.Config.AllowTerms[0].HostID != "a" {
		t.Fatal("configuration did not reach the engine")
	}
	encoded, err := json.Marshal(saved)
	if err != nil || string(encoded) != wire {
		t.Fatalf("privacy JSON changed: %s (%v)", encoded, err)
	}
}
