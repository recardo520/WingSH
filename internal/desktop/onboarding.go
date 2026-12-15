package desktop

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"wingsh/internal/buildinfo"
	"wingsh/internal/platform"
	"wingsh/internal/protocol"
)

// OnboardingStatus contains presentation preferences only, never host or AI data.
type OnboardingStatus struct {
	Version   string `json:"version"`
	Seen      bool   `json:"seen"`
	FirstUse  bool   `json:"first_use"`
	Automatic bool   `json:"automatic"`
}

type onboardingRecord struct {
	Schema       int      `json:"schema"`
	SeenVersions []string `json:"seen_versions"`
}

func readOnboardingRecord(dir string) (onboardingRecord, error) {
	record := onboardingRecord{Schema: 1, SeenVersions: []string{}}
	path := filepath.Join(dir, "onboarding.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return record, nil
	}
	if err != nil {
		return record, err
	}
	// This is an application-owned record, not an importable path. Reject
	// links and special files before opening (in particular, blocking FIFOs).
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return record, errors.New("Invalid onboarding preferences file")
	}
	file, err := os.Open(path)
	if err != nil {
		return record, err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return record, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return record, errors.New("Invalid onboarding preferences file")
	}
	record = onboardingRecord{}
	decoder := json.NewDecoder(io.LimitReader(file, (1<<20)+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil {
		return record, err
	}
	if decoder.Decode(new(any)) != io.EOF || record.Schema != 1 || record.SeenVersions == nil {
		return record, errors.New("Invalid onboarding preferences format")
	}
	for _, version := range record.SeenVersions {
		if version == "" || len(version) > 128 || strings.ContainsAny(version, "\x00\r\n") {
			return record, errors.New("Invalid onboarding version record")
		}
	}
	return record, nil
}

func onboardingStatus(dir, version, build string) (OnboardingStatus, error) {
	record, err := readOnboardingRecord(dir)
	if err != nil {
		return OnboardingStatus{}, err
	}
	return OnboardingStatus{Version: version, Seen: slices.Contains(record.SeenVersions, version), FirstUse: len(record.SeenVersions) == 0, Automatic: build != "" && build != "development"}, nil
}

func markOnboardingSeen(dir, version string) error {
	record, err := readOnboardingRecord(dir)
	if err != nil {
		return err
	}
	if slices.Contains(record.SeenVersions, version) {
		return nil
	}
	record.SeenVersions = append(record.SeenVersions, version)
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".onboarding-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := platform.RestrictPrivatePath(file.Name(), false); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, "onboarding.json"))
}

func (s *Service) GetOnboardingStatus() (OnboardingStatus, error) {
	s.onboardingMu.Lock()
	defer s.onboardingMu.Unlock()
	if s.core == nil {
		return OnboardingStatus{}, errors.New("Application preferences are unavailable")
	}
	return onboardingStatus(s.core.DataDirectory(), protocol.AppVersion, buildinfo.ID)
}

// The desktop determines the version. WebView callers cannot pre-dismiss a
// future release, and the AI RPC dispatcher never exposes this preference.
func (s *Service) MarkOnboardingSeen(version string) error {
	s.onboardingMu.Lock()
	defer s.onboardingMu.Unlock()
	if version != protocol.AppVersion {
		return errors.New("Onboarding version does not match the running application")
	}
	if s.core == nil {
		return errors.New("Application preferences are unavailable")
	}
	return markOnboardingSeen(s.core.DataDirectory(), version)
}
