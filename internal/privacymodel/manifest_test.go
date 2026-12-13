package privacymodel

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"testing"
)

func TestManifestCoversNativeDesktopArchitectures(t *testing.T) {
	r, err := gzip.NewReader(bytes.NewReader(manifestBytes))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var m manifest
	if err = json.NewDecoder(r).Decode(&m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"} {
		plan, ok := m.Platforms[key]
		if !ok || len(plan.Assets) == 0 || len(plan.Files) == 0 {
			t.Errorf("missing verified model data for %s", key)
		}
	}
}
