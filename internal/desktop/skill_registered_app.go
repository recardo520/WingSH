package desktop

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func windowsSkillApp(name, location, icon string) (string, skillEvidence) {
	id := skillAppID(name)
	if id == "" || strings.EqualFold(name, "ChatGPT") {
		return "", skillEvidence{}
	}
	// DisplayIcon is a resource path, not a command line. An .ico file or
	// an uninstaller alone does not establish an installed application.
	icon = strings.TrimSpace(icon)
	if strings.HasPrefix(icon, `"`) {
		if end := strings.Index(icon[1:], `"`); end >= 0 {
			icon = icon[1 : end+1]
		}
	} else if comma := strings.LastIndex(icon, ","); comma >= 0 {
		if _, err := strconv.Atoi(strings.TrimSpace(icon[comma+1:])); err == nil {
			icon = icon[:comma]
		}
	}
	for _, exe := range skillApps[id].executables {
		if strings.EqualFold(filepath.Base(icon), exe) && skillExecutable(icon, "windows") {
			return id, skillEvidence{"application", icon}
		}
		if path := filepath.Join(strings.Trim(location, `"`), exe); skillExecutable(path, "windows") {
			return id, skillEvidence{"application", path}
		}
	}
	return "", skillEvidence{}
}

func windowsStoreSkillApp(root string) (string, skillEvidence, error) {
	data, err := os.ReadFile(filepath.Join(root, "AppxManifest.xml"))
	if err != nil {
		return "", skillEvidence{}, err
	}
	var manifest struct {
		Identity struct {
			Name string `xml:"Name,attr"`
		}
		Applications []struct {
			Executable string `xml:"Executable,attr"`
		} `xml:"Applications>Application"`
	}
	if err := xml.Unmarshal(data, &manifest); err != nil {
		return "", skillEvidence{}, err
	}
	if manifest.Identity.Name == "OpenAI.Codex" {
		for _, app := range manifest.Applications {
			path := filepath.Join(root, filepath.FromSlash(strings.ReplaceAll(app.Executable, `\`, "/")))
			relative, err := filepath.Rel(root, path)
			if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && skillExecutable(path, "windows") {
				return "codex", skillEvidence{"application", path}, nil
			}
		}
	}
	return "", skillEvidence{}, nil
}
