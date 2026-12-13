package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func platformSkillApps(home string, _ []string) (map[string]skillEvidence, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	paths := []string{}
	var errs []error
	for _, root := range []string{filepath.Join(home, "Applications"), "/Applications"} {
		entries, err := os.ReadDir(root)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
		for _, entry := range entries {
			if skillAppID(strings.TrimSuffix(entry.Name(), ".app")) != "" && strings.HasSuffix(entry.Name(), ".app") {
				paths = append(paths, filepath.Join(root, entry.Name()))
			}
		}
	}
	apps, err := macSkillApps(ctx, paths)
	if err != nil {
		errs = append(errs, err)
	}
	// Spotlight discovers registered bundles moved outside Applications, including
	// renamed bundles with a known identifier. It never launches an AI program.
	var terms []string
	for _, spec := range skillApps {
		for _, id := range spec.bundles {
			terms = append(terms, `kMDItemCFBundleIdentifier == "`+id+`"`)
		}
		for _, name := range spec.names {
			terms = append(terms, `kMDItemFSName == "`+name+`.app"`)
		}
	}
	searchCtx, searchCancel := context.WithTimeout(ctx, 2*time.Second)
	defer searchCancel()
	cmd := exec.CommandContext(searchCtx, "/usr/bin/mdfind", "-0", "("+strings.Join(terms, " || ")+")")
	cmd.WaitDelay = 200 * time.Millisecond
	var out diagnosticBuffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		errs = append(errs, fmt.Errorf("Spotlight: %w", err))
	} else {
		indexed, err := macSkillApps(ctx, strings.Split(strings.TrimSuffix(out.String(), "\x00"), "\x00"))
		if err != nil {
			errs = append(errs, err)
		}
		for id, evidence := range indexed {
			apps[id] = evidence
		}
	}
	return apps, errors.Join(errs...)
}

func macSkillApps(ctx context.Context, paths []string) (map[string]skillEvidence, error) {
	apps := map[string]skillEvidence{}
	seen := map[string]bool{}
	var errs []error
	for _, path := range paths {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		plist := filepath.Join(path, "Contents", "Info.plist")
		if _, err := os.Stat(plist); errors.Is(err, os.ErrNotExist) {
			continue
		}
		cmd := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", plist)
		cmd.WaitDelay = 200 * time.Millisecond
		var out diagnosticBuffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", plist, err))
			continue
		}
		var info struct{ CFBundleIdentifier, CFBundleName, CFBundleExecutable string }
		if err := json.Unmarshal(out.Bytes(), &info); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", plist, err))
			continue
		}
		id := ""
		for candidate, spec := range skillApps {
			if slices.Contains(spec.bundles, info.CFBundleIdentifier) || len(spec.bundles) == 0 && skillAppID(info.CFBundleName) == candidate {
				id = candidate
				break
			}
		}
		if id == "" || info.CFBundleExecutable == "" || filepath.Base(info.CFBundleExecutable) != info.CFBundleExecutable {
			continue
		}
		executable := filepath.Join(path, "Contents", "MacOS", info.CFBundleExecutable)
		if skillExecutable(executable, "darwin") {
			apps[id] = skillEvidence{"application", executable}
		}
	}
	return apps, errors.Join(errs...)
}
